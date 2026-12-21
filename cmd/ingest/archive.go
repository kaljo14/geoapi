package main

import (
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
)

func archiveScan(root, source string, data []byte) (string, error) {
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("INGEST_ARCHIVE_DIR must be absolute")
	}
	directory := filepath.Join(root, source)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(directory, ".scan-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	compressed := gzip.NewWriter(temp)
	if _, err := compressed.Write(data); err != nil {
		compressed.Close()
		return "", err
	}
	if err := compressed.Close(); err != nil {
		return "", err
	}
	if err := temp.Sync(); err != nil {
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	name := digest(data) + ".jsonl.gz"
	if err := os.Rename(temp.Name(), filepath.Join(directory, name)); err != nil {
		return "", err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join(source, name)), nil
}
