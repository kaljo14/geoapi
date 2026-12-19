// Package cliinput opens local import files without following links outside the input root.
package cliinput

import (
	"errors"
	"os"
	"path/filepath"
)

// Open accepts repository-relative inputs and absolute paths in the working or temporary directories.
func Open(name string) (*os.File, error) {
	if filepath.IsLocal(name) {
		return os.OpenInRoot(".", name)
	}
	if filepath.IsAbs(name) {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		for _, root := range []string{cwd, os.TempDir(), "/tmp"} {
			if rel, err := filepath.Rel(root, name); err == nil && filepath.IsLocal(rel) {
				return os.OpenInRoot(root, rel)
			}
		}
	}
	return nil, errors.New("input must be under the working directory or a temporary directory")
}
