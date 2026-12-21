package main

import (
	"compress/gzip"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
)

func archiveScan(directory, source string, data []byte) (string, error) {
	if !filepath.IsAbs(directory) {
		return "", fmt.Errorf("INGEST_ARCHIVE_DIR must be absolute")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.MkdirAll(source, 0700); err != nil {
		return "", err
	}
	tempName := filepath.Join(source, ".scan-"+rand.Text()+".tmp")
	temp, err := root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tempName)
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
	name := filepath.Join(source, digest(data)+".jsonl.gz")
	if err := root.Rename(tempName, name); err != nil {
		return "", err
	}
	dir, err := root.Open(source)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return "", err
	}
	return filepath.ToSlash(name), nil
}
