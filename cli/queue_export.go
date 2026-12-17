package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Source-only CLI builds and targets without queue drivers leave this nil.
var queueFiles fs.FS

func runQueueExport(o globalOptions, out, errOut io.Writer, bundle fs.FS) int {
	if len(o.args) != 3 || o.args[1] != "export" || strings.TrimSpace(o.args[2]) == "" || strings.HasPrefix(o.args[2], "-") || o.watch != 0 {
		fmt.Fprintln(errOut, cliText(errOut, "用法：oss-transfer-cli queue export <新目录>"))
		return 2
	}
	if bundle == nil {
		fmt.Fprintln(errOut, cliText(errOut, "当前 CLI 未附带队列组件。请使用 Linux、macOS 或 Windows 的 amd64 或 arm64 平台包。"))
		return 1
	}
	dst := o.args[2]
	if err := exportQueue(bundle, dst); err != nil {
		fmt.Fprintln(errOut, cliTextf(errOut, "无法导出到 %s，请指定新目录。", dst), err)
		return 1
	}
	if o.json {
		if err := json.NewEncoder(out).Encode(map[string]any{"success": true, "directory": dst}); err != nil {
			return 1
		}
	} else {
		fmt.Fprintln(out, cliTextf(out, "队列组件已导出到 %s", dst))
	}
	return 0
}

// Restrict creation to a new private directory. Roll back only the paths
// we created, leaving any unrelated files untouched on a partial write.
func exportQueue(bundle fs.FS, dst string) (err error) {
	if err = os.Mkdir(dst, 0700); err != nil {
		return err
	}
	created := []string{dst}
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				_ = os.Remove(created[i])
			}
		}
	}()
	return fs.WalkDir(bundle, "queue", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == "queue" {
			if !entry.IsDir() {
				return fs.ErrInvalid
			}
			return nil
		}
		rel, ok := strings.CutPrefix(name, "queue/")
		if !ok || !fs.ValidPath(rel) || !filepath.IsLocal(rel) || strings.Contains(rel, "\\") {
			return fs.ErrInvalid
		}
		path := filepath.Join(dst, filepath.FromSlash(rel))
		if entry.IsDir() {
			if err := os.Mkdir(path, 0700); err != nil {
				return err
			}
			created = append(created, path)
			return nil
		}
		if !entry.Type().IsRegular() {
			return fs.ErrInvalid
		}
		src, err := bundle.Open(name)
		if err != nil {
			return err
		}
		defer src.Close()
		mode := fs.FileMode(0600)
		if rel == "oss-transfer-queue" || rel == "oss-transfer-queue.exe" {
			mode = 0700
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		created = append(created, path)
		_, err = io.Copy(file, src)
		return errors.Join(err, file.Close())
	})
}
