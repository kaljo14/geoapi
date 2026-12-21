package main

import (
	"compress/gzip"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func archiveScan(directory, source string, data []byte) (string, error) {
	if !filepath.IsAbs(directory) {
		return "", fmt.Errorf("INGEST_ARCHIVE_DIR must be absolute")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(source, 0700); err != nil {
		return "", err
	}
	tempName := filepath.Join(source, ".scan-"+rand.Text()+".tmp")
	temp, err := root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Remove(tempName) }()
	defer func() { _ = temp.Close() }()
	compressed := gzip.NewWriter(temp)
	if _, err := compressed.Write(data); err != nil {
		return "", errors.Join(err, compressed.Close())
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
	if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
		return "", err
	}
	return filepath.ToSlash(name), nil
}
