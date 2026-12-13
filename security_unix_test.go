//go:build !windows

package gitconfig

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigRejectsNonRegularFilesUnix(t *testing.T) {
	t.Parallel()

	t.Run("rejects FIFO without blocking", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		fifoPath := filepath.Join(td, "evil.fifo")
		require.NoError(t, syscall.Mkfifo(fifoPath, 0o600))

		cfg, err := LoadConfig(fifoPath)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrReadConfig)
		assert.Nil(t, cfg)
	})

	t.Run("rejects included FIFO without blocking", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		fifoPath := filepath.Join(td, "inc.fifo")
		require.NoError(t, syscall.Mkfifo(fifoPath, 0o600))

		cfgPath := filepath.Join(td, "config")
		require.NoError(t, os.WriteFile(cfgPath, []byte("[include]\n\tpath = "+fifoPath+"\n"), 0o600))

		cfg, err := LoadConfig(cfgPath)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrReadConfig)
		assert.Nil(t, cfg)
	})

	t.Run("rejects /dev/urandom device node", func(t *testing.T) {
		t.Parallel()

		if _, err := os.Stat("/dev/urandom"); err != nil {
			t.Skip("/dev/urandom not available")
		}

		cfg, err := LoadConfig("/dev/urandom")
		require.Error(t, err)
		require.ErrorIs(t, err, ErrReadConfig)
		assert.Nil(t, cfg)
	})
}

func TestFlushRawAtomicPermissionsAndSymlinkRefusal(t *testing.T) {
	t.Parallel()

	t.Run("tightens looser file permissions to 0600", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		fn := filepath.Join(td, "config")
		require.NoError(t, os.WriteFile(fn, []byte("[core]\n\teditor = vi\n"), 0o644))
		// Explicitly chmod in case umask masked group/other bits.
		require.NoError(t, os.Chmod(fn, 0o644))

		cfg, err := LoadConfig(fn)
		require.NoError(t, err)

		require.NoError(t, cfg.Set("core.editor", "vim"))

		fi, err := os.Stat(fn)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	})

	t.Run("refuses symlink to existing file", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		target := filepath.Join(td, "target")
		link := filepath.Join(td, "config")

		require.NoError(t, os.WriteFile(target, []byte("original-content"), 0o600))
		require.NoError(t, os.Symlink(target, link))

		cfg := &Config{path: link}
		err := cfg.Set("core.editor", "vim")
		require.Error(t, err)
		require.ErrorIs(t, err, ErrWriteConfig)

		// Target must be completely untouched.
		got, err := os.ReadFile(target)
		require.NoError(t, err)
		assert.Equal(t, "original-content", string(got))

		// No stray temp files left behind.
		entries, err := os.ReadDir(td)
		require.NoError(t, err)
		assert.Len(t, entries, 2)
	})

	t.Run("refuses dangling symlink", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		target := filepath.Join(td, "nonexistent-target")
		link := filepath.Join(td, "config")

		require.NoError(t, os.Symlink(target, link))

		cfg := &Config{path: link}
		err := cfg.Set("core.editor", "vim")
		require.Error(t, err)
		require.ErrorIs(t, err, ErrWriteConfig)

		_, statErr := os.Stat(target)
		assert.True(t, os.IsNotExist(statErr))
	})
}
