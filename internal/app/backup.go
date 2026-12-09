package app

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

func (a *App) backupData() {
	// Dialog methods block until answered. Running them from the UI callback
	// would freeze the window (and the proxy controls) for as long as the
	// picker is open, so the whole flow runs on a worker.
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "导出 myclash 备份",
			DefaultPath: "myclash-backup.zip",
			Filters:     []mygo.FileFilter{{Name: "ZIP", Extensions: []string{"zip"}}},
		})
		if err != nil || path == "" {
			return
		}
		if err := writeZip(path, a.dataDir, true); err != nil {
			a.setError(err)
			return
		}
		a.setStatus("备份已保存：" + path)
	}()
}

func (a *App) restoreData() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.win,
			Title:   "选择 myclash 备份",
			Filters: []mygo.FileFilter{{Name: "ZIP", Extensions: []string{"zip"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		hasScripts, err := backupHasScripts(paths[0])
		if err != nil {
			a.setError(err)
			return
		}
		if hasScripts {
			// A backup can carry overrides/global.js, which runs on every config
			// build. Restoring it silently would be a script-execution path; ask.
			res, err := mygo.Dialog.Message(mygo.MessageOptions{
				Parent:  a.win,
				Type:    mygo.MessageWarning,
				Title:   "备份包含脚本",
				Message: "这个备份包含覆写脚本，恢复后会在每次构建配置时执行。",
				Detail:  "只恢复你自己制作或信任的备份。继续恢复？",
				Buttons: []string{"取消", "恢复"},
			})
			if err != nil || res.Button != 1 {
				return
			}
		}
		if err := unzipInto(paths[0], a.dataDir); err != nil {
			a.setError(err)
			return
		}
		a.setStatus("备份已恢复，重启应用生效")
		a.requestRelaunch()
	}()
}

func (a *App) exportDiagnostics() {
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "导出诊断包",
			DefaultPath: "myclash-diagnostics.zip",
			Filters:     []mygo.FileFilter{{Name: "ZIP", Extensions: []string{"zip"}}},
		})
		if err != nil || path == "" {
			return
		}
		if err := writeZip(path, a.dataDir, false); err != nil {
			a.setError(err)
			return
		}
		a.setStatus("诊断包已保存：" + path)
	}()
}

func (a *App) openDataDir() {
	if err := mygo.Shell.OpenPath(a.dataDir); err != nil {
		a.setError(err)
	}
}

// resetData wipes the user data directory. The removal error must not be
// swallowed: relaunching on top of a half-deleted directory mixes stale
// profiles, settings and logs into what the user was told would be a clean
// slate, and the next launch then fails in confusing ways.
func (a *App) resetData() {
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:  a.win,
			Type:    mygo.MessageWarning,
			Title:   "重置 myclash",
			Message: "删除所有配置、设置和缓存？",
			Detail:  "此操作不可撤销。备份文件不会被删除。",
			Buttons: []string{"取消", "重置"},
		})
		if err != nil || res.Button != 1 {
			return
		}
		if err := os.RemoveAll(a.dataDir); err != nil {
			a.setError(fmt.Errorf("重置失败，数据未完全删除: %w", err))
			return
		}
		a.requestRelaunch()
	}()
}

func writeZip(dest, dataDir string, includeProfiles bool) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	defer zw.Close()
	// 诊断包 is sent to someone else, so it must not contain the file with the
	// WebDAV password (and the subscription tokens in profiles.yaml). A backup
	// is meant to be restored, so it needs both.
	files := []string{"window-state.json"}
	if includeProfiles {
		files = append(files, "settings.yaml", "profiles.yaml", "logs/core.log", "overrides", "profiles")
	}
	for _, rel := range files {
		p := filepath.Join(dataDir, rel)
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if st.IsDir() {
			err = filepath.Walk(p, func(path string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() {
					return err
				}
				return zipOne(zw, dataDir, path)
			})
			if err != nil {
				return err
			}
			continue
		}
		if err := zipOne(zw, dataDir, p); err != nil {
			return err
		}
	}
	return nil
}

func zipOne(zw *zip.Writer, root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	w, err := zw.Create(filepath.ToSlash(rel))
	if err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(w, in)
	return err
}

// restoreAllowList is the set of paths a backup may write.
//
// A backup is an untrusted file (it can come from a shared drive, a chat or a
// hijacked WebDAV account). The old code accepted any local path, so a crafted
// zip could replace overrides/global.js — the script that runs on every config
// build — and get arbitrary JavaScript executed on the next start. Restoring is
// allowed to bring back user data, never to introduce files the app executes
// without the user's explicit action.
var restoreAllowList = []string{
	"settings.yaml",
	"profiles.yaml",
	"window-state.json",
	"traffic.jsonl",
	"overrides/",
	"profiles/",
}

// restoreAllowed reports whether a zip entry may be written.
//
// `overrides/` and `profiles/` are user data (override YAML, scripts, profile
// YAML) and are restored, but the restore is announced to the user so a script
// that changes behaviour is not silent. Executables, DLLs and anything outside
// the known layout are refused.
func restoreAllowed(name string) bool {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(name)))
	if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return false
	}
	for _, prefix := range restoreAllowList {
		if strings.HasSuffix(prefix, "/") {
			if strings.HasPrefix(clean, prefix) && len(clean) > len(prefix) {
				ext := strings.ToLower(filepath.Ext(clean))
				switch ext {
				case ".exe", ".dll", ".bat", ".cmd", ".ps1", ".scr", ".com", ".msi":
					return false
				}
				return true
			}
			continue
		}
		if clean == prefix {
			return true
		}
	}
	return false
}

// maxRestoreSize bounds the total uncompressed size, so a zip bomb cannot fill
// the disk. Backups of real data are a few MB.
const maxRestoreSize = 256 << 20

func unzipInto(src, dst string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	var total int64
	for _, f := range r.File {
		if !filepath.IsLocal(filepath.FromSlash(f.Name)) {
			return fmt.Errorf("备份包含非法路径 %q", f.Name)
		}
		if !restoreAllowed(f.Name) {
			return fmt.Errorf("备份包含不应恢复的文件 %q（只允许设置、配置与覆写）", f.Name)
		}
		total += int64(f.UncompressedSize64)
		if total > maxRestoreSize {
			return fmt.Errorf("备份解压后超过 %d MB，已拒绝", maxRestoreSize>>20)
		}
	}

	for _, f := range r.File {
		path := filepath.Join(dst, filepath.FromSlash(f.Name))
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(path, 0o700); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(path)
		if err != nil {
			rc.Close()
			return err
		}
		// Copy at most the advertised size plus one byte, so a zip whose header
		// lies about its size cannot write more than the budget allowed.
		n, err := io.CopyN(out, rc, int64(f.UncompressedSize64)+1)
		rc.Close()
		out.Close()
		if err != nil && err != io.EOF {
			return err
		}
		if n > int64(f.UncompressedSize64) {
			return fmt.Errorf("备份文件 %q 大小与声明不符", f.Name)
		}
	}
	return nil
}

// backupHasScripts reports whether a backup carries JavaScript overrides, which
// execute on every config build and therefore deserve an explicit confirmation.
func backupHasScripts(src string) (bool, error) {
	r, err := zip.OpenReader(src)
	if err != nil {
		return false, err
	}
	defer r.Close()
	for _, f := range r.File {
		name := filepath.ToSlash(f.Name)
		if strings.HasPrefix(name, "overrides/") && strings.HasSuffix(strings.ToLower(name), ".js") {
			return true, nil
		}
	}
	return false, nil
}
