package workspace

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	// PreviewTextLimit 是文本/HTML 在线预览最多读取的字节数，超过时返回截断标记，避免大文件把内存和浏览器拖死。
	PreviewTextLimit = 256 << 10
	// PreviewHexLimit 是二进制文件十六进制预览读取的字节数。
	PreviewHexLimit = 256
)

// FilePreview 描述一个工作区文件的预览信息：文本/HTML 返回截断后的正文，二进制返回前若干字节的十六进制摘要，
// 图片/PDF 返回类型与大小，由前端用流式文件接口直接渲染。
type FilePreview struct {
	Path         string   `json:"path"`
	Name         string   `json:"name"`
	Size         int64    `json:"size"`
	ModTime      int64    `json:"mod_time"`
	Kind         string   `json:"kind"` // text | html | image | pdf | binary
	MIME         string   `json:"mime"`
	Binary       bool     `json:"binary"`
	Preview      string   `json:"preview,omitempty"`
	HexDump      []string `json:"hex_dump,omitempty"`
	Truncated    bool     `json:"truncated"`
	PreviewBytes int      `json:"preview_bytes"`
	LimitBytes   int      `json:"limit_bytes"`
	LineCount    int      `json:"line_count,omitempty"`
}

// ContentTypeForFile 返回工作区文件对外流式读取时使用的内容类型；HTML/XML 等主动降级为纯文本避免同源脚本执行。
func ContentTypeForFile(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".html", ".htm", ".xml":
		return "text/plain; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".json", ".jsonc":
		return "application/json; charset=utf-8"
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	}
	if IsText(name) {
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return ""
}

func trimUTF8Tail(sample []byte) []byte {
	for i := 0; i < 3 && len(sample) > 0; i++ {
		if utf8.Valid(sample) {
			return sample
		}
		sample = sample[:len(sample)-1]
	}
	return sample
}

func previewLooksBinary(sample []byte) bool {
	if len(sample) == 0 {
		return false
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	if utf8.Valid(sample) {
		return false
	}
	// 只截了固定长度时最后一个多字节字符可能被截断，去掉最多 3 个尾部字节再判断。
	return !utf8.Valid(trimUTF8Tail(sample))
}

func formatHexDump(data []byte) []string {
	lines := make([]string, 0, (len(data)+15)/16)
	for off := 0; off < len(data); off += 16 {
		chunk := data[off:]
		if len(chunk) > 16 {
			chunk = chunk[:16]
		}
		var hexPart strings.Builder
		for i := 0; i < 16; i++ {
			if i > 0 {
				hexPart.WriteByte(' ')
			}
			if i < len(chunk) {
				hexPart.WriteString(hex.EncodeToString(chunk[i : i+1]))
			} else {
				hexPart.WriteString("  ")
			}
		}
		var ascii strings.Builder
		for _, b := range chunk {
			if b >= 0x20 && b < 0x7f {
				ascii.WriteByte(b)
			} else {
				ascii.WriteByte('.')
			}
		}
		lines = append(lines, fmt.Sprintf("%08x  %s  |%s|", off, hexPart.String(), ascii.String()))
	}
	return lines
}

// InspectFile 读取工作区文件的预览元信息，支持文本/HTML 截断预览与二进制十六进制摘要；不会为图片/PDF 读取完整内容。
func InspectFile(root, rel string, limitBytes int) (FilePreview, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return FilePreview{}, err
	}
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		return FilePreview{}, fmt.Errorf("文件不存在：%s", clean)
	}
	if limitBytes <= 0 {
		limitBytes = PreviewTextLimit
	}
	if limitBytes > 1<<20 {
		limitBytes = 1 << 20
	}
	f, err := os.Open(full)
	if err != nil {
		return FilePreview{}, err
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(clean))
	out := FilePreview{
		Path: clean, Name: filepath.Base(clean), Size: st.Size(), ModTime: st.ModTime().Unix(),
		LimitBytes: limitBytes,
	}
	ctype := ContentTypeForFile(clean)
	if ctype == "" {
		sample := make([]byte, 512)
		n, _ := io.ReadFull(f, sample)
		ctype = http.DetectContentType(sample[:n])
	}
	out.MIME = ctype

	switch {
	case ext == ".html" || ext == ".htm":
		out.Kind = "html"
	case ext == ".pdf":
		out.Kind = "pdf"
	case IsImage(clean):
		out.Kind = "image"
	case IsText(clean):
		out.Kind = "text"
	default:
		// 未知扩展名先嗅探：UTF-8 可读文本也允许在线看，二进制则走十六进制摘要。
		sample := make([]byte, 4096)
		n, _ := io.ReadFull(f, sample)
		sample = sample[:n]
		if previewLooksBinary(sample) {
			out.Kind = "binary"
		} else {
			out.Kind = "text"
		}
	}

	if out.Kind == "image" || out.Kind == "pdf" {
		return out, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return FilePreview{}, err
	}
	if out.Kind == "binary" {
		out.Binary = true
		raw := make([]byte, PreviewHexLimit)
		n, _ := io.ReadFull(f, raw)
		raw = raw[:n]
		if len(raw) == 0 && st.Size() > 0 {
			return FilePreview{}, fmt.Errorf("读取文件失败：%s", clean)
		}
		out.HexDump = formatHexDump(raw)
		out.PreviewBytes = n
		out.Truncated = st.Size() > int64(n)
		out.LineCount = 0
		return out, nil
	}

	// 文本/HTML：最多读取 limitBytes+1 判断是否截断；截断时裁到合法 UTF-8 边界。
	buf := make([]byte, limitBytes+1)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	out.Truncated = int64(n) > int64(limitBytes)
	if len(buf) > limitBytes {
		buf = buf[:limitBytes]
	}
	if out.Truncated {
		buf = trimUTF8Tail(buf)
	}
	if previewLooksBinary(buf) {
		// 扩展名像文本但内容其实是二进制：降级为十六进制摘要。
		out.Kind = "binary"
		out.Binary = true
		out.MIME = http.DetectContentType(buf)
		if len(buf) > PreviewHexLimit {
			buf = buf[:PreviewHexLimit]
		}
		out.HexDump = formatHexDump(buf)
		out.PreviewBytes = len(buf)
		out.Truncated = st.Size() > int64(len(buf))
		out.Preview = ""
		return out, nil
	}
	out.Preview = string(buf)
	out.PreviewBytes = len(buf)
	if out.Preview != "" {
		out.LineCount = strings.Count(out.Preview, "\n") + 1
	}
	return out, nil
}
