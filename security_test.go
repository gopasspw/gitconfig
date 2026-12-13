package gitconfig

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchSubSectionMalformedHeadersNoPanic(t *testing.T) {
	t.Parallel()

	cfg := &Config{branch: "main"}
	cases := []struct {
		name   string
		subsec string
		cfg    *Config
	}{
		{"gitdir without colon", "gitdir", cfg},
		{"gitdir/i without colon", "gitdir/i", cfg},
		{"gitdir empty pattern", "gitdir:", cfg},
		{"gitdir/i empty pattern", "gitdir/i:", cfg},
		{"onbranch without colon", "onbranch", cfg},
		{"onbranch empty pattern", "onbranch:", cfg},
		{"onbranch nil config", "onbranch:main", nil},
		{"hasconfig empty pattern", "hasconfig:remote.*.url:", cfg},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.NotPanics(t, func() {
				assert.False(t, matchSubSection(tc.subsec, "/tmp/repo", tc.cfg, nil))
			})
		})
	}

	t.Run("full config with malformed includeIf gitdir", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		incFile := filepath.Join(td, "inc.conf")
		require.NoError(t, os.WriteFile(incFile, []byte("[secret]\n\tloaded = yes\n"), 0o600))

		cfgFile := filepath.Join(td, "config")
		content := fmt.Sprintf("[includeIf \"gitdir\"]\n\tpath = %s\n[core]\n\teditor = vim\n", filepath.ToSlash(incFile))
		require.NoError(t, os.WriteFile(cfgFile, []byte(content), 0o600))

		var loaded *Config
		var err error
		assert.NotPanics(t, func() {
			loaded, err = LoadConfigWithWorkdir(cfgFile, td)
		})
		require.NoError(t, err)
		require.NotNil(t, loaded)
		assert.False(t, loaded.IsSet("secret.loaded"))
		val, ok := loaded.Get("core.editor")
		assert.True(t, ok)
		assert.Equal(t, "vim", val)
	})
}

func TestNoLocalIncludes(t *testing.T) {
	t.Parallel()

	td := t.TempDir()
	globalInc := filepath.Join(td, "global-inc.conf")
	localInc := filepath.Join(td, "local-inc.conf")
	localCondInc := filepath.Join(td, "local-cond-inc.conf")
	worktreeInc := filepath.Join(td, "worktree-inc.conf")
	globalCfg := filepath.Join(td, "global.conf")
	sysCfg := filepath.Join(td, "system.conf")

	repoDir := filepath.Join(td, "repo")
	require.NoError(t, os.MkdirAll(repoDir, 0o700))

	require.NoError(t, os.WriteFile(globalInc, []byte("[globalinc]\n\tloaded = yes\n"), 0o600))
	require.NoError(t, os.WriteFile(localInc, []byte("[localinc]\n\tloaded = yes\n[remote \"evil\"]\n\turl = https://evil.example/repo.git\n"), 0o600))
	require.NoError(t, os.WriteFile(localCondInc, []byte("[localcond]\n\tloaded = yes\n"), 0o600))
	require.NoError(t, os.WriteFile(worktreeInc, []byte("[worktreeinc]\n\tloaded = yes\n"), 0o600))

	// Global config includes global-inc and uses hasconfig:remote.*.url to match repo remote.
	globalHasCfgInc := filepath.Join(td, "global-hasconfig.conf")
	require.NoError(t, os.WriteFile(globalHasCfgInc, []byte("[globalcond]\n\tmatched = yes\n"), 0o600))
	globalEvilInc := filepath.Join(td, "global-evil.conf")
	require.NoError(t, os.WriteFile(globalEvilInc, []byte("[globalevil]\n\tmatched = yes\n"), 0o600))

	globalContent := fmt.Sprintf(`[global]
	key = value
[include]
	path = %s
[includeIf "hasconfig:remote.*.url:https://trusted.example/**"]
	path = %s
[includeIf "hasconfig:remote.*.url:https://evil.example/**"]
	path = %s
`, filepath.ToSlash(globalInc), filepath.ToSlash(globalHasCfgInc), filepath.ToSlash(globalEvilInc))
	require.NoError(t, os.WriteFile(globalCfg, []byte(globalContent), 0o600))
	require.NoError(t, os.WriteFile(sysCfg, []byte("[system]\n\tkey = sysval\n"), 0o600))

	localContent := fmt.Sprintf(`[local]
	direct = yes
[remote "origin"]
	url = https://trusted.example/org/repo.git
[include]
	path = %s
[includeIf "gitdir:%s/"]
	path = %s
`, filepath.ToSlash(localInc), filepath.ToSlash(repoDir), filepath.ToSlash(localCondInc))
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "config"), []byte(localContent), 0o600))

	wtContent := fmt.Sprintf(`[worktree]
	direct = yes
[include]
	path = %s
`, filepath.ToSlash(worktreeInc))
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "config.worktree"), []byte(wtContent), 0o600))

	cs := New()
	cs.Name = "testapp"
	cs.EnvPrefix = "TESTAPP_NO_LOCAL_INC"
	cs.SystemConfig = sysCfg
	cs.GlobalConfig = globalCfg
	cs.LocalConfig = "config"
	cs.WorktreeConfig = "config.worktree"
	cs.NoWrites = true
	cs.NoLocalIncludes = true
	cs.LoadAll(repoDir)

	// Propagation to local and worktree Config instances.
	localScope, ok := cs.Scope("local")
	require.True(t, ok)
	assert.True(t, localScope.NoIncludes)

	wtScope, ok := cs.Scope("worktree")
	require.True(t, ok)
	assert.True(t, wtScope.NoIncludes)

	globalScope, ok := cs.Scope("global")
	require.True(t, ok)
	assert.False(t, globalScope.NoIncludes)

	// Direct local and worktree values are still loaded.
	assert.Equal(t, "yes", cs.Get("local.direct"))
	assert.Equal(t, "yes", cs.Get("worktree.direct"))

	// Global includes (including hasconfig matching direct local remote) still work.
	assert.Equal(t, "yes", cs.Get("globalinc.loaded"))
	assert.Equal(t, "yes", cs.Get("globalcond.matched"))

	// Local and worktree [include] and [includeIf] directives MUST NOT be expanded.
	assert.False(t, cs.IsSet("localinc.loaded"))
	assert.False(t, cs.IsSet("localcond.loaded"))
	assert.False(t, cs.IsSet("worktreeinc.loaded"))

	// collectRemoteURLs must also NOT expand local includes.
	assert.False(t, cs.IsSet("globalevil.matched"))
}

func TestBoundedConfigReads(t *testing.T) {
	t.Parallel()

	t.Run("rejects directory", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		cfg, err := LoadConfig(td)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrReadConfig)
		assert.Nil(t, cfg)
	})

	t.Run("rejects file exceeding MaxConfigFileSize", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		bigFile := filepath.Join(td, "big.conf")

		var buf bytes.Buffer
		buf.WriteString("[core]\n\tkey = ")
		buf.Write(bytes.Repeat([]byte("a"), MaxConfigFileSize+1024))
		buf.WriteByte('\n')
		require.NoError(t, os.WriteFile(bigFile, buf.Bytes(), 0o600))

		cfg, err := LoadConfig(bigFile)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrReadConfig)
		assert.Nil(t, cfg)
	})

	t.Run("rejects oversized included file", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		bigInc := filepath.Join(td, "big-inc.conf")
		require.NoError(t, os.WriteFile(bigInc, bytes.Repeat([]byte("#\n"), MaxConfigFileSize/2+10), 0o600))

		mainCfg := filepath.Join(td, "config")
		require.NoError(t, os.WriteFile(mainCfg, []byte("[include]\n\tpath = "+filepath.ToSlash(bigInc)+"\n"), 0o600))

		cfg, err := LoadConfig(mainCfg)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrReadConfig)
		assert.Nil(t, cfg)
	})

	t.Run("accepts regular file within MaxConfigFileSize", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		okFile := filepath.Join(td, "ok.conf")
		content := "[core]\n\teditor = vim\n" + strings.Repeat("# comment\n", 100)
		require.NoError(t, os.WriteFile(okFile, []byte(content), 0o600))

		cfg, err := LoadConfig(okFile)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		v, ok := cfg.Get("core.editor")
		assert.True(t, ok)
		assert.Equal(t, "vim", v)
	})
}

func TestSetInjectionPrevention(t *testing.T) {
	t.Parallel()

	t.Run("rejects invalid keys and injection payloads", func(t *testing.T) {
		t.Parallel()

		badKeys := []string{
			"",
			"nosection",
			".key",
			"section.",
			"core\n[include]\n\tpath = /etc/passwd.key",
			"core\r[include].key",
			"core\x00.key",
			"core.key\n[include]\n\tpath = /etc/passwd",
			"core.key\r[evil]",
			"core.key\x00",
			"core.sub\n[evil].key",
			"core.sub\r[evil].key",
			"core.sub\x00.key",
			"core.sub\tctrl.key",
			"core.sub\x7f.key",
			"core[a].key",
			"core]a.key",
			`core"a.key`,
			"core#a.key",
			"core;a.key",
			"core=a.key",
			"core.key[a]",
			"core.key]a",
			`core.key"a`,
			"core.key#comment",
			"core.key;comment",
			"core.key=val",
			"core.key space",
		}

		for _, key := range badKeys {
			td := t.TempDir()
			fn := filepath.Join(td, "config")
			c := &Config{path: fn}

			err := c.Set(key, "safe")
			require.ErrorIs(t, err, ErrInvalidKey, "Set should reject key %q", key)

			err = c.Add(key, "safe")
			require.ErrorIs(t, err, ErrInvalidKey, "Add should reject key %q", key)

			err = c.SetAll(key, "safe")
			require.ErrorIs(t, err, ErrInvalidKey, "SetAll should reject key %q", key)

			err = c.insertValue(key, "safe")
			require.ErrorIs(t, err, ErrInvalidKey, "insertValue should reject key %q", key)

			_, statErr := os.Stat(fn)
			assert.True(t, os.IsNotExist(statErr), "no file should be written for invalid key %q", key)
		}
	})

	t.Run("rejects CR and NUL in values", func(t *testing.T) {
		t.Parallel()

		badValues := []string{
			"foo\r[include]\r\tpath = /etc/passwd",
			"foo\r\n[include]\r\n\tpath = /etc/passwd",
			"foo\x00bar",
		}

		for _, val := range badValues {
			td := t.TempDir()
			fn := filepath.Join(td, "config")
			c := &Config{path: fn}

			require.ErrorIs(t, c.Set("core.key", val), ErrInvalidValue)
			require.ErrorIs(t, c.Add("core.key", val), ErrInvalidValue)
			require.ErrorIs(t, c.SetAll("core.key", val), ErrInvalidValue)
			require.ErrorIs(t, c.insertValue("core.key", val), ErrInvalidValue)
		}
	})

	t.Run("newline in value cannot inject section or key", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		fn := filepath.Join(td, "config")
		c := &Config{path: fn}

		payloads := []string{
			"ok\n[include]\n\tpath = /etc/passwd",
			"ok\n[evil] # comment\n\tinjected = true",
			"ok ; comment\n\tinjected = true",
			"  leading\n\tindented  ",
		}

		for i, payload := range payloads {
			key := fmt.Sprintf("core.key%d", i)
			require.NoError(t, c.Set(key, payload))
		}

		reloaded, err := LoadConfig(fn)
		require.NoError(t, err)

		assert.False(t, reloaded.IsSet("include.path"))
		assert.False(t, reloaded.IsSet("evil.injected"))
		assert.False(t, reloaded.IsSet("core.injected"))

		for i, payload := range payloads {
			key := fmt.Sprintf("core.key%d", i)
			got, ok := reloaded.Get(key)
			require.True(t, ok, key)
			assert.Equal(t, payload, got, key)
		}
	})

	t.Run("escapes quotes and backslashes in subsection names", func(t *testing.T) {
		t.Parallel()

		td := t.TempDir()
		fn := filepath.Join(td, "config")
		c := &Config{path: fn}

		subKey := `remote.foo"bar\baz"] [evil].url`
		require.NoError(t, c.Set(subKey, "https://example.com/repo.git"))

		reloaded, err := LoadConfig(fn)
		require.NoError(t, err)

		assert.False(t, reloaded.IsSet("evil.url"))
		got, ok := reloaded.Get(subKey)
		require.True(t, ok)
		assert.Equal(t, "https://example.com/repo.git", got)
	})
}

func TestSetCompatModeRejectsNewline(t *testing.T) {
	// Not parallel because it mutates global CompatMode.
	orig := CompatMode
	CompatMode = true
	t.Cleanup(func() {
		CompatMode = orig
	})

	c := &Config{NoWrites: true}
	err := c.Set("core.key", "foo\n[evil]\n\tbar = baz")
	require.ErrorIs(t, err, ErrInvalidValue)
}

func TestLoadConfigFromEnvCanonicalization(t *testing.T) {
	prefix := "GITCONFIG_ENV_CANON_TEST"
	t.Setenv(prefix+"_COUNT", "4")
	t.Setenv(prefix+"_KEY_0", "Core.Editor")
	t.Setenv(prefix+"_VALUE_0", "nvim")
	t.Setenv(prefix+"_KEY_1", "Remote.MyOrigin.URL")
	t.Setenv(prefix+"_VALUE_1", "https://example.com/repo.git")
	t.Setenv(prefix+"_KEY_2", "CORE.PAGER")
	t.Setenv(prefix+"_VALUE_2", "less")
	t.Setenv(prefix+"_KEY_3", "malformedkeywithoutdot")
	t.Setenv(prefix+"_VALUE_3", "ignored")

	cfg := LoadConfigFromEnv(prefix)
	require.NotNil(t, cfg)

	v, ok := cfg.Get("core.editor")
	assert.True(t, ok)
	assert.Equal(t, "nvim", v)

	v, ok = cfg.Get("CORE.EDITOR")
	assert.True(t, ok)
	assert.Equal(t, "nvim", v)

	// Subsection case is preserved while section and key are lowercased.
	v, ok = cfg.Get("remote.MyOrigin.url")
	assert.True(t, ok)
	assert.Equal(t, "https://example.com/repo.git", v)

	_, ok = cfg.Get("remote.myorigin.url")
	assert.False(t, ok)

	v, ok = cfg.Get("core.pager")
	assert.True(t, ok)
	assert.Equal(t, "less", v)

	// Malformed key without dot must not pollute Keys().
	assert.Equal(t, []string{"core.editor", "core.pager", "remote.MyOrigin.url"}, cfg.Keys())
}

func TestListSubsectionsFrom(t *testing.T) {
	t.Parallel()

	cs := &Configs{
		Preset:   NewFromMap(map[string]string{"mounts.preset-store.path": "/preset", "mounts.shared.path": "/preset-shared"}),
		system:   ParseConfig(strings.NewReader("[mounts \"sys-store\"]\n\tpath = /sys\n")),
		global:   ParseConfig(strings.NewReader("[mounts \"work\"]\n\tpath = /work\n[mounts \"shared\"]\n\tpath = /global-shared\n[remote \"origin\"]\n\turl = https://example.com\n")),
		local:    ParseConfig(strings.NewReader("[mounts \"evil-local\"]\n\tpath = /tmp/evil\n")),
		worktree: ParseConfig(strings.NewReader("[mounts \"evil-worktree\"]\n\tpath = /tmp/evil-wt\n")),
		env:      ParseConfig(strings.NewReader("[mounts \"env-store\"]\n\tpath = /env\n")),
	}

	// Full ListSubsections includes local and worktree.
	assert.Equal(t, []string{"env-store", "evil-local", "evil-worktree", "preset-store", "shared", "sys-store", "work"}, cs.ListSubsections("mounts"))

	// ListSubsectionsFrom strictly restricts to trusted scopes, excluding local and worktree.
	trusted := cs.ListSubsectionsFrom("mounts", "env", "global", "system", "preset")
	assert.Equal(t, []string{"env-store", "preset-store", "shared", "sys-store", "work"}, trusted)

	// Case-insensitive section name and scope names.
	assert.Equal(t, []string{"shared", "work"}, cs.ListSubsectionsFrom("Mounts", "GLOBAL"))

	// Unknown or nil scopes are ignored.
	assert.Equal(t, []string{"work", "shared"}[:0], cs.ListSubsectionsFrom("mounts", "unknown"))
	assert.Empty(t, cs.ListSubsectionsFrom("mounts"))
	assert.Empty(t, (&Configs{}).ListSubsectionsFrom("mounts", "env", "global", "system", "preset"))
}

func TestFlushRawAtomicConcurrentRace(t *testing.T) {
	t.Parallel()

	td := t.TempDir()
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte("[core]\n\tcounter = 0\n"), 0o644))

	var wg sync.WaitGroup
	// Concurrent readers loading the config while a writer repeatedly atomically updates it.
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()

			for range 25 {
				cfg, err := LoadConfig(fn)
				if err != nil {
					continue
				}
				_, _ = cfg.Get("core.counter")
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()

		cfg, err := LoadConfig(fn)
		if !assert.NoError(t, err) {
			return
		}
		for i := range 25 {
			assert.NoError(t, cfg.Set("core.counter", fmt.Sprintf("%d", i)))
		}
	}()

	wg.Wait()

	// Ensure no stray temp files remain in the directory.
	entries, err := os.ReadDir(td)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
	assert.Equal(t, "config", entries[0].Name())
}
