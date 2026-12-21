package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveScanPreservesReplayBytes(t *testing.T) {
	root := t.TempDir()
	data := []byte("{\"test\":\"scan\"}\n")
	for range 2 {
		ref, err := archiveScan(root, "imot_sale", data)
		if err != nil {
			t.Fatal(err)
		}
		if want := "imot_sale/" + digest(data) + ".jsonl.gz"; ref != want {
			t.Fatalf("reference = %q, want %q", ref, want)
		}
		file, err := os.OpenInRoot(root, ref)
		if err != nil {
			t.Fatal(err)
		}
		reader, err := gzip.NewReader(file)
		if err != nil {
			t.Fatal(errors.Join(err, file.Close()))
		}
		saved, err := io.ReadAll(reader)
		if err := errors.Join(err, reader.Close(), file.Close()); err != nil || !bytes.Equal(saved, data) {
			t.Fatalf("archived data = %q, read error = %v", saved, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "imot_sale"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("archive should contain one file after a repeated write: %v, %v", entries, err)
	}
	if _, err := archiveScan("relative/archive", "imot_sale", data); err == nil {
		t.Fatal("expected relative archive paths to be rejected")
	}
}
