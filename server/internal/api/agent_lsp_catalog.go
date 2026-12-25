package api

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// lspCatalogEntry 是设置页语言服务器向导的一项：推荐命令、适用扩展名、当前是否已安装以及手动安装提示。
type lspCatalogEntry struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	ServerName  string          `json:"server_name"`
	Command     string          `json:"command"`
	Args        []string        `json:"args"`
	LanguageID  string          `json:"language_id"`
	Extensions  []string        `json:"extensions"`
	Installed   bool            `json:"installed"`
	Path        string          `json:"path,omitempty"`
	Installable bool            `json:"installable"`
	InstallHint string          `json:"install_hint"`
	Config      LSPServerConfig `json:"config"`
}

type lspCatalogSpec struct {
	key, name, serverName, command, languageID, hint string
	args, bins, extensions                           []string
	alternates                                       []lspCatalogAlt
}

type lspCatalogAlt struct {
	serverName, command string
	args                []string
}

var lspCatalogSpecs = []lspCatalogSpec{
	{
		key: "go", name: "Go (gopls)", serverName: "gopls", command: "gopls",
		args: []string{"serve"}, bins: []string{"gopls"}, languageID: "go", extensions: []string{".go"},
		hint: "go install golang.org/x/tools/gopls@latest（需要本机安装 Go，并把 $(go env GOPATH)/bin 加入 PATH 或复制到 /usr/local/bin）",
	},
	{
		key: "typescript", name: "TypeScript / JavaScript", serverName: "typescript", command: "typescript-language-server",
		args: []string{"--stdio"}, bins: []string{"typescript-language-server"}, languageID: "typescript",
		extensions: []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"},
		hint:       "npm install -g typescript typescript-language-server",
	},
	{
		key: "python", name: "Python (pyright / pylsp)", serverName: "pyright", command: "pyright-langserver",
		args: []string{"--stdio"}, bins: []string{"pyright-langserver", "pyright-langserver.py", "pylsp"}, languageID: "python", extensions: []string{".py"},
		hint:       "pipx install pyright（或 npm install -g pyright；也支持 pipx install python-lsp-server 提供 pylsp）",
		alternates: []lspCatalogAlt{{serverName: "pylsp", command: "pylsp"}},
	},
	{
		key: "cpp", name: "C / C++ (clangd)", serverName: "clangd", command: "clangd",
		bins: []string{"clangd"}, languageID: "c", extensions: []string{".c", ".h", ".cc", ".cpp", ".hpp"},
		hint: "apt-get install clangd（或 dnf install clang-tools-extra），也可从 clangd 官方发布页下载后放入 /usr/local/bin",
	},
	{
		key: "rust", name: "Rust (rust-analyzer)", serverName: "rust-analyzer", command: "rust-analyzer",
		bins: []string{"rust-analyzer"}, languageID: "rust", extensions: []string{".rs"},
		hint: "rustup component add rust-analyzer（或安装 rust-analyzer 发行版后加入 PATH）",
	},
	{
		key: "json", name: "JSON (vscode-json-language-server)", serverName: "jsonls", command: "vscode-json-language-server",
		args: []string{"--stdio"}, bins: []string{"vscode-json-language-server"}, languageID: "json", extensions: []string{".json", ".jsonc"},
		hint: "npm install -g vscode-langservers-extracted",
	},
}

func lspFirstBinary(bins ...string) string {
	for _, b := range bins {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

func lspCatalog() []lspCatalogEntry {
	out := make([]lspCatalogEntry, 0, len(lspCatalogSpecs))
	hasPkgMgr := func(bin string) bool { _, err := exec.LookPath(bin); return err == nil }
	for _, sp := range lspCatalogSpecs {
		e := lspCatalogEntry{
			Key: sp.key, Name: sp.name, ServerName: sp.serverName, Command: sp.command,
			Args: append([]string{}, sp.args...), LanguageID: sp.languageID,
			Extensions: append([]string{}, sp.extensions...), InstallHint: sp.hint,
		}
		path := lspFirstBinary(sp.bins...)
		cmd := sp.command
		args := sp.args
		serverName := sp.serverName
		if path == "" {
			for _, alt := range sp.alternates {
				if p := lspFirstBinary(alt.command); p != "" {
					path = p
					cmd = alt.command
					args = alt.args
					serverName = alt.serverName
					break
				}
			}
		} else if filepath.Base(path) != sp.command {
			// 例如 python 实际找到的是 pylsp，则推荐配置也写 pylsp。
			for _, alt := range sp.alternates {
				if filepath.Base(path) == alt.command {
					cmd = alt.command
					args = alt.args
					serverName = alt.serverName
				}
			}
		}
		e.Command = cmd
		e.Args = append([]string{}, args...)
		e.ServerName = serverName
		e.Installed = path != ""
		e.Path = path
		e.Config = LSPServerConfig{
			Command: cmd, Args: append([]string{}, args...), LanguageID: sp.languageID,
			Extensions: append([]string{}, sp.extensions...),
		}
		switch sp.key {
		case "go":
			e.Installable = hasPkgMgr("go")
		case "typescript", "json":
			e.Installable = hasPkgMgr("npm")
		case "python":
			e.Installable = hasPkgMgr("pipx") || hasPkgMgr("pip3") || hasPkgMgr("npm")
		case "cpp", "rust":
			e.Installable = hasPkgMgr("apt-get") || hasPkgMgr("dnf") || hasPkgMgr("yum")
		}
		out = append(out, e)
	}
	return out
}

func lspDetectedCommands() []string {
	out := []string{}
	for _, e := range lspCatalog() {
		if e.Installed {
			out = append(out, e.Command)
		}
	}
	return out
}

func lspCatalogEntryForExt(ext string) (lspCatalogEntry, bool) {
	ext = strings.ToLower(strings.TrimSpace(ext))
	for _, e := range lspCatalog() {
		for _, x := range e.Extensions {
			if x == ext {
				return e, true
			}
		}
	}
	return lspCatalogEntry{}, false
}

// lspInstallGuideForExt 返回某个扩展名对应语言服务器的明确手动安装指引。
func lspInstallGuideForExt(ext string) string {
	if e, ok := lspCatalogEntryForExt(ext); ok {
		return e.Name + "：" + e.InstallHint
	}
	return "支持 Go（gopls）、TypeScript/JavaScript（typescript-language-server）、Python（pyright-langserver / pylsp）、C/C++（clangd）、Rust（rust-analyzer）、JSON（vscode-json-language-server）"
}

func lspAllInstallGuides() string {
	lines := []string{}
	for _, sp := range lspCatalogSpecs {
		lines = append(lines, "- "+sp.name+"："+sp.hint)
	}
	return strings.Join(lines, "\n")
}

func lspInstallHintByKey(key string) string {
	for _, sp := range lspCatalogSpecs {
		if sp.key == key {
			return sp.name + "：" + sp.hint
		}
	}
	return ""
}
