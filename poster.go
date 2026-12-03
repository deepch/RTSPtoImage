package main

import (
	"os"
	"path/filepath"
	"strings"
)

var posterDir = "posters"

func writePoster(name string, data []byte) error {
	clean := strings.ReplaceAll(name, string(os.PathSeparator), "_")
	clean = filepath.Base(clean)
	if clean == "." || clean == "" || clean == ".." || clean == string(filepath.Separator) {
		clean = "stream"
	}
	dir := posterDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, clean+".*.jpg")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	dest := filepath.Join(dir, clean+".jpg")
	if err := os.Rename(tmpName, dest); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
