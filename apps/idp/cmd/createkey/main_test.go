package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestThePrivateKeyIsForItsOwnerOnlyAndNeverOverwritten(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "createkey")
	output, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput()
	require.NoError(t, err, string(output))
	createKey := func() (string, error) {
		command := exec.Command(program)
		command.Dir = dir
		output, err := command.CombinedOutput()
		return string(output), err
	}

	message, err := createKey()
	require.NoError(t, err, message)
	private := filepath.Join(dir, "private.pem")
	info, err := os.Stat(private)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	key, err := os.ReadFile(private)
	require.NoError(t, err)

	message, err = createKey()
	assert.Error(t, err)
	assert.Contains(t, message, "private.pem")
	assert.NotContains(t, message, "panic")
	kept, err := os.ReadFile(private)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(key, kept), "an existing key is kept")

	// A public key without its private one is kept too, and leaves no half pair.
	require.NoError(t, os.Remove(private))
	_, err = createKey()
	assert.Error(t, err)
	assert.NoFileExists(t, private)
}
