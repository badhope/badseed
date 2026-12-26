package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"

	"badseed.local/internal/workspace"
)

const (
	maxSyncFiles      = 2000
	maxSyncTotalBytes = 64 << 20
	maxSyncFileBytes  = 8 << 20
	manifestRelPath   = ".badseed/remote-manifest.json"
)

var skippedSyncDirs = map[string]bool{".git": true, "node_modules": true, ".badseed": true, ".venv": true, "__pycache__": true}

type ManifestFile struct {
	LocalHash  string `json:"local_hash"`
	RemoteHash string `json:"remote_hash"`
	Size       int64  `json:"size"`
	ModTime    int64  `json:"remote_mtime"`
}

type SyncManifest struct {
	Version      int                     `json:"version"`
	ConnectionID string                  `json:"connection_id,omitempty"`
	RemoteRoot   string                  `json:"remote_root,omitempty"`
	SyncedAt     int64                   `json:"synced_at"`
	Files        map[string]ManifestFile `json:"files"`
}

type SyncConflict struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type SyncResult struct {
	Direction  string         `json:"direction"` // pull | push
	DryRun     bool           `json:"dry_run"`
	Changed    int            `json:"changed"` // 实际（或演练中计划）写入数
	Skipped    int            `json:"skipped"`
	Conflicts  []SyncConflict `json:"conflicts"`
	Bytes      int64          `json:"bytes"`
	Files      []string       `json:"files,omitempty"`
	ManifestAt int64          `json:"manifest_at,omitempty"`
}

func loadManifest(localRoot string) (SyncManifest, bool, error) {
	p := filepath.Join(localRoot, filepath.FromSlash(manifestRelPath))
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return SyncManifest{Version: 1, Files: map[string]ManifestFile{}}, false, nil
	}
	if err != nil {
		return SyncManifest{}, false, err
	}
	var m SyncManifest
	if err := json.Unmarshal(raw, &m); err != nil || m.Files == nil {
		return SyncManifest{}, false, errors.New("同步清单已损坏，请检查项目内 .badseed/remote-manifest.json")
	}
	if m.Version == 0 {
		m.Version = 1
	}
	return m, true, nil
}

func saveManifest(localRoot string, m SyncManifest) error {
	m.Version = 1
	m.SyncedAt = time.Now().Unix()
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(localRoot, filepath.FromSlash(manifestRelPath))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hashLocalFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := ioCopy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func ioCopy(dst interface{ Write([]byte) (int, error) }, src interface{ Read([]byte) (int, error) }) (int64, error) {
	buf := make([]byte, 64*1024)
	var total int64
	for {
		n, er := src.Read(buf)
		if n > 0 {
			if _, ew := dst.Write(buf[:n]); ew != nil {
				return total, ew
			}
			total += int64(n)
		}
		if er != nil {
			if errors.Is(er, os.ErrClosed) {
				return total, er
			}
			if errors.Is(er, errEOF) || er.Error() == "EOF" {
				return total, nil
			}
			return total, er
		}
	}
}

var errEOF = errors.New("EOF")

type remoteFile struct {
	Rel     string
	Size    int64
	ModTime int64
}

func (c *Client) walkRemote(root string) ([]remoteFile, error) {
	if c.execRuntimeFiles() {
		return c.walkRemoteExec(root)
	}
	sc, err := c.SFTP()
	if err != nil {
		return nil, err
	}
	var out []remoteFile
	var total int64
	var walk func(abs, rel string, depth int) error
	walk = func(abs, rel string, depth int) error {
		if depth > 12 {
			return nil
		}
		infos, err := sc.ReadDir(abs)
		if err != nil {
			return fmt.Errorf("读取远程目录 %s 失败：%w", rel, err)
		}
		sort.Slice(infos, func(i, j int) bool { return infos[i].Name() < infos[j].Name() })
		for _, info := range infos {
			name := info.Name()
			if name == "." || name == ".." || skippedSyncDirs[name] {
				continue
			}
			r := name
			if rel != "" {
				r = rel + "/" + name
			}
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if info.IsDir() {
				if err := walk(path.Join(abs, name), r, depth+1); err != nil {
					return err
				}
				continue
			}
			if len(out) >= maxSyncFiles {
				return fmt.Errorf("远程文件超过 %d 个，已中止同步（请缩小远程根目录）", maxSyncFiles)
			}
			if info.Size() > maxSyncFileBytes {
				return fmt.Errorf("远程文件 %s 超过 8MB，已中止同步", r)
			}
			total += info.Size()
			if total > maxSyncTotalBytes {
				return errors.New("远程目录总大小超过 64MB，已中止同步（请缩小远程根目录）")
			}
			out = append(out, remoteFile{Rel: r, Size: info.Size(), ModTime: info.ModTime().Unix()})
		}
		return nil
	}
	if err := walk(root, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

type localFile struct {
	Rel  string
	Abs  string
	Size int64
	Hash string
}

func walkLocal(localRoot string) ([]localFile, error) {
	var out []localFile
	var total int64
	builtinSkills := workspace.BuiltinSkillContents()
	err := filepath.WalkDir(localRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == localRoot {
			return nil
		}
		rel, er := filepath.Rel(localRoot, p)
		if er != nil {
			return er
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skippedSyncDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if len(out) >= maxSyncFiles {
			return fmt.Errorf("本地文件超过 %d 个，已中止同步", maxSyncFiles)
		}
		// 自动种入且未被改动的内置技能不参与推送/拉取，避免污染远程仓库。
		if want, ok := builtinSkills[rel]; ok {
			if got, er := os.ReadFile(p); er == nil && bytes.Equal(got, want) {
				return nil
			}
		}
		info, er := d.Info()
		if er != nil {
			return er
		}
		if info.Size() > maxSyncFileBytes {
			return fmt.Errorf("本地文件 %s 超过 8MB，已中止同步", rel)
		}
		total += info.Size()
		if total > maxSyncTotalBytes {
			return errors.New("本地工作区总大小超过 64MB，已中止同步")
		}
		hash, _, er := hashLocalFile(p)
		if er != nil {
			return er
		}
		out = append(out, localFile{Rel: rel, Abs: p, Size: info.Size(), Hash: hash})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}

func (c *Client) remoteFileInfo(root, rel string) (exists bool, hash string, size, mtime int64, err error) {
	if c.execRuntimeFiles() {
		data, _, er := c.readFileExec(root, rel, maxSyncFileBytes)
		if er != nil {
			if errors.Is(er, ErrRemoteNotFound) {
				return false, "", 0, 0, nil
			}
			return false, "", 0, 0, er
		}
		return true, hashBytes(data), int64(len(data)), 0, nil
	}
	sc, err := c.SFTP()
	if err != nil {
		return false, "", 0, 0, err
	}
	rootAbs, err := NormalizeRemoteRoot(root)
	if err != nil {
		return false, "", 0, 0, err
	}
	if err := ensureNoSymlinkComponents(sc, rootAbs, rel, true); err != nil {
		return false, "", 0, 0, err
	}
	abs := path.Join(rootAbs, rel)
	st, err := sc.Lstat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || strings.Contains(strings.ToLower(err.Error()), "no such file") {
			return false, "", 0, 0, nil
		}
		return false, "", 0, 0, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return false, "", 0, 0, errors.New("不接受符号链接")
	}
	if st.IsDir() {
		return false, "", 0, 0, errors.New("目标是目录")
	}
	if st.Size() > maxSyncFileBytes {
		return false, "", st.Size(), st.ModTime().Unix(), ErrTooLarge
	}
	f, err := sc.Open(abs)
	if err != nil {
		return false, "", 0, 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := ioCopy(h, f)
	if err != nil {
		return false, "", 0, 0, err
	}
	return true, hex.EncodeToString(h.Sum(nil)), n, st.ModTime().Unix(), nil
}

func (c *Client) readRemoteLimited(root, rel string, max int64) ([]byte, error) {
	if c.execRuntimeFiles() {
		data, _, err := c.readFileExec(root, rel, max)
		return data, err
	}
	sc, err := c.SFTP()
	if err != nil {
		return nil, err
	}
	f, err := sc.Open(path.Join(root, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := readAllLimit(f, max)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func readAllLimit(r *sftp.File, max int64) ([]byte, error) {
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 32*1024)
	var total int64
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			total += int64(n)
			if total > max {
				return nil, ErrTooLarge
			}
			buf = append(buf, tmp[:n]...)
		}
		if err != nil {
			if err.Error() == "EOF" {
				return buf, nil
			}
			return nil, err
		}
	}
}

// safeLocalTarget 把相对路径解析到 localRoot 内，并拒绝任何一级符号链接，避免拉取写入越界。
func safeLocalTarget(localRoot, rel string) (string, error) {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsAny(rel, "\x00\r\n") {
		return "", errors.New("非法的本地相对路径")
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("本地路径超出项目工作区")
	}
	cur := filepath.Clean(localRoot)
	target := filepath.Join(cur, filepath.FromSlash(clean))
	parts := strings.Split(clean, "/")
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("本地工作区路径包含符号链接，已拒绝拉取写入")
		}
	}
	return target, nil
}

// SyncPull 把远程根目录拉取到本地项目工作区。本地有未同步改动时默认跳过并报告冲突，force=true 才覆盖。
func (c *Client) SyncPull(ctx context.Context, remoteRoot, localRoot, connID string, dryRun, force bool) (SyncResult, error) {
	root, err := NormalizeRemoteRoot(remoteRoot)
	if err != nil {
		return SyncResult{}, err
	}
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		return SyncResult{}, err
	}
	manifest, _, err := loadManifest(localRoot)
	if err != nil {
		return SyncResult{}, err
	}
	files, err := c.walkRemote(root)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{Direction: "pull", DryRun: dryRun, Conflicts: []SyncConflict{}}
	manifest.ConnectionID = connID
	manifest.RemoteRoot = root
	for _, rf := range files {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		localPath, perr := safeLocalTarget(localRoot, rf.Rel)
		if perr != nil {
			return res, perr
		}
		old, known := manifest.Files[rf.Rel]
		localExists := false
		localHash := ""
		if st, er := os.Lstat(localPath); er == nil {
			if st.IsDir() {
				res.Skipped++
				continue
			}
			localExists = true
			localHash, _, er = hashLocalFile(localPath)
			if er != nil {
				return res, er
			}
		}
		// Docker/WSL 执行模式不依赖 mtime 快路径，每次都按内容哈希比对，避免容器内时间戳精度差异导致漏同步。
		remoteUnchanged := !c.execRuntimeFiles() && known && old.Size == rf.Size && old.ModTime == rf.ModTime && old.RemoteHash != ""
		if remoteUnchanged {
			if !localExists {
				// 本地缺失但在清单中：按远程内容恢复（远程未变，直接下载）。
				remoteUnchanged = false
			} else {
				// 远程没有新变化：保留本地现状（本地改动留给后续 push），不误报冲突。
				res.Skipped++
				continue
			}
		}
		data, err := c.readRemoteLimited(root, rf.Rel, maxSyncFileBytes)
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				return res, fmt.Errorf("远程文件 %s 超过 8MB，已中止同步", rf.Rel)
			}
			return res, fmt.Errorf("读取远程文件 %s 失败：%w", rf.Rel, err)
		}
		remoteHash := hashBytes(data)
		if known && remoteHash == old.RemoteHash && old.RemoteHash != "" {
			// 只是 mtime/size 元数据变化，内容未变：保留本地现状，仅刷新清单里的远程元信息。
			if !dryRun {
				localMf := old.LocalHash
				if localExists {
					localMf = localHash
				}
				manifest.Files[rf.Rel] = ManifestFile{LocalHash: localMf, RemoteHash: remoteHash, Size: rf.Size, ModTime: rf.ModTime}
			}
			res.Skipped++
			continue
		}
		// 远程内容有变（或新文件）：先检查本地未同步修改冲突。
		if localExists && !force {
			if !known || localHash != old.LocalHash {
				if localHash != remoteHash {
					res.Conflicts = append(res.Conflicts, SyncConflict{Path: rf.Rel, Reason: "本地文件有未同步修改"})
					res.Skipped++
					continue
				}
			}
		}
		if dryRun {
			res.Changed++
			res.Bytes += int64(len(data))
			res.Files = append(res.Files, rf.Rel)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
			return res, err
		}
		tmp := localPath + ".bs-pull-tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return res, err
		}
		if err := os.Rename(tmp, localPath); err != nil {
			_ = os.Remove(tmp)
			return res, err
		}
		manifest.Files[rf.Rel] = ManifestFile{LocalHash: remoteHash, RemoteHash: remoteHash, Size: rf.Size, ModTime: rf.ModTime}
		res.Changed++
		res.Bytes += int64(len(data))
		res.Files = append(res.Files, rf.Rel)
	}
	if !dryRun {
		if err := saveManifest(localRoot, manifest); err != nil {
			return res, err
		}
		res.ManifestAt = manifest.SyncedAt
	}
	return res, nil
}

// SyncPush 把本地项目工作区推送到远程根目录。默认 dryRun=true 只做演练；实际写入需由调用方确认。
func (c *Client) SyncPush(ctx context.Context, remoteRoot, localRoot, connID string, dryRun, force bool) (SyncResult, error) {
	root, err := NormalizeRemoteRoot(remoteRoot)
	if err != nil {
		return SyncResult{}, err
	}
	manifest, _, err := loadManifest(localRoot)
	if err != nil {
		return SyncResult{}, err
	}
	localFiles, err := walkLocal(localRoot)
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{Direction: "push", DryRun: dryRun, Conflicts: []SyncConflict{}}
	var sc *sftp.Client
	if !c.execRuntimeFiles() {
		sc, err = c.SFTP()
		if err != nil {
			return res, err
		}
	}
	for _, lf := range localFiles {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		remoteRel := path.Join(root, lf.Rel)
		old, known := manifest.Files[lf.Rel]
		if known && old.LocalHash == lf.Hash && old.RemoteHash != "" {
			// 本地未改：远程未变则跳过，远程被改则报告冲突，远程已删除则允许补传。
			exists, rh, _, _, er := c.remoteFileInfo(root, lf.Rel)
			if er != nil {
				return res, er
			}
			if exists && rh == old.RemoteHash {
				res.Skipped++
				continue
			}
			if exists && rh != old.RemoteHash && !force {
				res.Conflicts = append(res.Conflicts, SyncConflict{Path: lf.Rel, Reason: "远程文件自上次同步后已被修改，请先拉取或确认强制覆盖"})
				res.Skipped++
				continue
			}
			if !exists || force {
				// 远程缺失时补传；force 时继续走下方覆盖上传。
			}
		}
		exists, remoteHash, remoteSize, remoteMtime, er := c.remoteFileInfo(root, lf.Rel)
		if er != nil {
			if errors.Is(er, ErrTooLarge) {
				return res, fmt.Errorf("远程文件 %s 超过 8MB，已中止同步", lf.Rel)
			}
			return res, fmt.Errorf("检查远程文件 %s 失败：%w", lf.Rel, er)
		}
		if exists {
			if !known {
				if remoteHash != lf.Hash && !force {
					res.Conflicts = append(res.Conflicts, SyncConflict{Path: lf.Rel, Reason: "远程已存在不同内容的文件，请先拉取或确认强制覆盖"})
					res.Skipped++
					continue
				}
			} else if remoteHash != old.RemoteHash && remoteHash != lf.Hash && !force {
				res.Conflicts = append(res.Conflicts, SyncConflict{Path: lf.Rel, Reason: "远程文件自上次同步后已被修改"})
				res.Skipped++
				continue
			}
		}
		if known && old.LocalHash == lf.Hash && exists && remoteHash == lf.Hash {
			// 双方一致，补齐清单
			if !dryRun {
				manifest.Files[lf.Rel] = ManifestFile{LocalHash: lf.Hash, RemoteHash: lf.Hash, Size: lf.Size, ModTime: remoteMtime}
			}
			res.Skipped++
			continue
		}
		if exists && remoteHash == lf.Hash {
			if !dryRun {
				manifest.Files[lf.Rel] = ManifestFile{LocalHash: lf.Hash, RemoteHash: lf.Hash, Size: lf.Size, ModTime: remoteMtime}
			}
			res.Skipped++
			continue
		}
		if dryRun {
			res.Changed++
			res.Bytes += lf.Size
			res.Files = append(res.Files, lf.Rel)
			continue
		}
		data, err := os.ReadFile(lf.Abs)
		if err != nil {
			return res, err
		}
		if len(data) > maxSyncFileBytes {
			return res, fmt.Errorf("本地文件 %s 超过 8MB，已中止同步", lf.Rel)
		}
		if _, err := c.WriteFile(root, lf.Rel, data); err != nil {
			return res, fmt.Errorf("上传 %s 失败：%w", lf.Rel, err)
		}
		var mtime int64
		var rsize int64 = int64(len(data))
		if sc != nil {
			if st, _ := sc.Lstat(remoteRel); st != nil {
				mtime = st.ModTime().Unix()
				rsize = st.Size()
			}
		}
		manifest.Files[lf.Rel] = ManifestFile{LocalHash: lf.Hash, RemoteHash: lf.Hash, Size: rsize, ModTime: mtime}
		_ = remoteSize
		res.Changed++
		res.Bytes += int64(len(data))
		res.Files = append(res.Files, lf.Rel)
	}
	if !dryRun {
		if err := saveManifest(localRoot, manifest); err != nil {
			return res, err
		}
		res.ManifestAt = manifest.SyncedAt
	}
	return res, nil
}
