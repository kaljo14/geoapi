package cliinput

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestInputRoots(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	require.NoError(t, os.WriteFile("input", []byte("ok"), 0600))
	for _, path := range []string{"input", filepath.Join(dir, "input")} {
		f, err := Open(path)
		require.NoError(t, err)
		require.NoError(t, f.Close())
	}
	require.NoError(t, os.Symlink("/etc/passwd", "link"))
	for _, path := range []string{"../input", "/etc/passwd", "link"} {
		_, err := Open(path)
		require.Error(t, err)
	}
}
