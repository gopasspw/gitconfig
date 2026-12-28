package gitconfig

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/gopasspw/gopass/pkg/set"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInsertOnce(t *testing.T) {
	t.Parallel()

	c := &Config{
		NoWrites: true,
	}

	require.NoError(t, c.insertValue("foo.bar", "baz"))
	assert.Equal(t, `[foo]
	bar = baz
`, c.raw.String())
}

func TestConditionalIncludeOnBranch(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()

	// base config
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[core]
	int = 7
  [includeIf "onbranch:main"]
	path = main.config
  [includeIf "onbranch:feat/*"]
    path = feat.config
  [includeIf "onbranch:feat/**/test"]
    path = feat-test.config`), 0o600))

	// main.config, should be included on main branch
	fnMain := filepath.Join(td, "main.config")
	require.NoError(t, os.WriteFile(fnMain, []byte(`[core]
	int = 8`), 0o600))

	// feat.config, should be included on feature branches
	fnFeat := filepath.Join(td, "feat.config")
	require.NoError(t, os.WriteFile(fnFeat, []byte(`[core]
	int = 9`), 0o600))

	// feat-test.config, should be included on feature test branches
	fnFeatTest := filepath.Join(td, "feat-test.config")
	require.NoError(t, os.WriteFile(fnFeatTest, []byte(`[core]
	int = 10`), 0o600))

	// test with no branch set
	cfg, err := LoadConfig(fn)
	require.NoError(t, err)
	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7"}, vs)

	// test with main branch
	require.NoError(t, os.MkdirAll(filepath.Join(td, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(td, ".git", "HEAD"), []byte("ref: refs/heads/main"), 0o644))
	cfg, err = LoadConfigWithWorkdir(fn, td)
	require.NoError(t, err)
	vs, ok = cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "8"}, vs)

	// test with feature branch
	require.NoError(t, os.WriteFile(filepath.Join(td, ".git", "HEAD"), []byte("ref: refs/heads/feat/test"), 0o644))
	cfg, err = LoadConfigWithWorkdir(fn, td)
	require.NoError(t, err)
	vs, ok = cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.ElementsMatch(t, []string{"7", "9", "10"}, vs)

	// test with feature test branch
	require.NoError(t, os.WriteFile(filepath.Join(td, ".git", "HEAD"), []byte("ref: refs/heads/feat/foo/bar/test"), 0o644))
	cfg, err = LoadConfigWithWorkdir(fn, td)
	require.NoError(t, err)
	vs, ok = cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "10"}, vs)
}

func TestConditionalIncludeOnBranchInIncludedFile(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()

	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[include]
	path = first.config`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "first.config"), []byte(`[includeIf "onbranch:main"]
	path = second.config`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "second.config"), []byte(`[includeIf "onbranch:main"]
	path = third.config`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "third.config"), []byte(`[core]
	int = 8`), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(td, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(td, ".git", "HEAD"), []byte("ref: refs/heads/main"), 0o644))

	cfg, err := LoadConfigWithWorkdir(fn, td)
	require.NoError(t, err)
	v, ok := cfg.Get("core.int")
	assert.True(t, ok)
	assert.Equal(t, "8", v)
}

func TestConditionalIncludeGitDirI(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()
	tdSub := filepath.Join(td, "SUB")
	require.NoError(t, os.Mkdir(tdSub, 0o755))

	// base config
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(fmt.Sprintf(`[core]
	int = 7
  [includeIf "gitdir/i:%s/"]
    path = sub.config`, strings.ToUpper(tdSub))), 0o600))

	// sub.config, should be included
	fnSub := filepath.Join(td, "sub.config")
	require.NoError(t, os.WriteFile(fnSub, []byte(`[core]
	int = 9`), 0o600))

	cfg, err := LoadConfigWithWorkdir(fn, tdSub)
	require.NoError(t, err)
	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "9"}, vs)
}

func TestConditionalIncludeHasConfigRemoteURL(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()

	// base config
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[core]
	int = 7
[remote "origin"]
	url = https://github.com/gopasspw/gitconfig.git
[remote "work"]
	url = git@github.com:example/work.git
  [includeIf "hasconfig:remote.*.url:https://github.com/gopasspw/**"]
	path = match.config
  [includeIf "hasconfig:remote.*.url:git@example.com:**"]
	path = nomatch.config`), 0o600))

	// match.config, should be included
	fnMatch := filepath.Join(td, "match.config")
	require.NoError(t, os.WriteFile(fnMatch, []byte(`[core]
	int = 8`), 0o600))

	// nomatch.config, should NOT be included
	fnNoMatch := filepath.Join(td, "nomatch.config")
	require.NoError(t, os.WriteFile(fnNoMatch, []byte(`[core]
	int = 9`), 0o600))

	cfg, err := LoadConfig(fn)
	require.NoError(t, err)
	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "8"}, vs)
}

func TestConditionalIncludeHasConfigRemoteURLFromOtherScope(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()
	t.Setenv("GOPASS_HOMEDIR", td)

	// the global config defines a condition that only matches a remote which
	// is defined in the local config
	globalPath := filepath.Join(td, "global")
	require.NoError(t, os.WriteFile(globalPath, []byte(`[remote "origin"]
	url = https://github.com/gopasspw/gitconfig.git
  [includeIf "hasconfig:remote.*.url:https://github.com/gopasspw/**"]
	path = global-match.config
  [includeIf "hasconfig:remote.*.url:git@github.com:example/**"]
	path = global-cross.config`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "global-match.config"), []byte(`[global]
	matched = yes`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "global-cross.config"), []byte(`[global]
	cross = yes`), 0o600))

	// the local config defines a remote and a condition matching it
	localPath := filepath.Join(td, "local")
	require.NoError(t, os.WriteFile(localPath, []byte(`[remote "upstream"]
	url = git@github.com:example/upstream.git
  [includeIf "hasconfig:remote.*.url:git@github.com:example/**"]
	path = local-match.config`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "local-match.config"), []byte(`[local]
	matched = yes`), 0o600))

	c := New()
	c.SystemConfig = filepath.Join(td, "system")
	c.GlobalConfig = "global"
	c.LocalConfig = "local"
	c.WorktreeConfig = "worktree"
	c.EnvPrefix = "GPTEST_HASCONFIG"
	c.LoadAll(td)

	assert.Equal(t, "yes", c.GetGlobal("global.matched"))
	assert.Equal(t, "yes", c.GetGlobal("global.cross"))
	assert.Equal(t, "yes", c.GetLocal("local.matched"))
}

func TestInsertMultipleSameKey(t *testing.T) {
	t.Parallel()

	c := &Config{
		NoWrites: true,
	}

	require.NoError(t, c.Set("foo.bar", "baz"))
	assert.Equal(t, `[foo]
	bar = baz
`, c.raw.String())
	require.NoError(t, c.Set("foo.bar", "zab"))
	assert.Equal(t, `[foo]
	bar = zab
`, c.raw.String())
}

func TestConfigKeys(t *testing.T) {
	t.Parallel()

	c := ParseConfig(strings.NewReader(configSampleGopass))
	c.NoWrites = true

	assert.Equal(t, []string{
		"core.autoimport",
		"core.cliptimeout",
		"core.editor",
		"core.exportkeys",
		"core.notifications",
		"core.pager",
		"domain-alias.foo.com.insteadof",
		"generate.autoclip",
		"mounts.foo/sub.path",
		"mounts.path",
		"mounts.work.path",
		"show.safecontent",
	}, c.Keys())

	assert.Equal(t, []string{
		"mounts.foo/sub.path",
		"mounts.path",
		"mounts.work.path",
	}, c.List("mounts."))

	assert.Empty(t, c.List("does-not-exist."))
	assert.Len(t, c.List(""), len(c.Keys()))
}

func TestConfigKeysEmpty(t *testing.T) {
	t.Parallel()

	// zero value config / nil vars
	c := &Config{}
	assert.Equal(t, []string{}, c.Keys())
	assert.Equal(t, []string{}, c.List(""))
	assert.Empty(t, c.Entries())

	// nil receiver must not panic
	var nilCfg *Config
	assert.Equal(t, []string{}, nilCfg.Keys())
	assert.Equal(t, []string{}, nilCfg.List(""))
	assert.Empty(t, nilCfg.Entries())
}

func TestConfigKeysMultiValue(t *testing.T) {
	t.Parallel()

	c := ParseConfig(strings.NewReader(configSampleGopass))
	c.NoWrites = true

	// a multi-value key is listed only once
	keys := c.Keys()
	seen := 0
	for _, k := range keys {
		if k == "domain-alias.foo.com.insteadof" {
			seen++
		}
	}
	assert.Equal(t, 1, seen)
}

func TestConfigEntriesIsCopy(t *testing.T) {
	t.Parallel()

	c := ParseConfig(strings.NewReader(configSampleGopass))
	c.NoWrites = true

	entries := c.Entries()
	// keys are canonical, i.e. section and key name are lowercased while the
	// subsection retains its case
	require.Equal(t, []string{"foo.de", "foo.it"}, entries["domain-alias.foo.com.insteadof"])

	// modifying the returned map or value slices must not affect the Config
	entries["core.editor"][0] = "emacs"
	entries["injected.key"] = []string{"value"}
	delete(entries, "generate.autoclip")

	editor, ok := c.Get("core.editor")
	require.True(t, ok)
	assert.Equal(t, "vim", editor)
	assert.False(t, c.IsSet("injected.key"))
	assert.True(t, c.IsSet("generate.autoclip"))

	vs, ok := c.GetAll("domain-alias.foo.com.insteadOf")
	require.True(t, ok)
	assert.Equal(t, []string{"foo.de", "foo.it"}, vs)
}

func TestConfigGetAllIsCopy(t *testing.T) {
	t.Parallel()

	c := ParseConfig(strings.NewReader(configSampleGopass))
	c.NoWrites = true

	vs, ok := c.GetAll("domain-alias.foo.com.insteadOf")
	require.True(t, ok)
	vs[0] = "mutated"

	again, ok := c.GetAll("domain-alias.foo.com.insteadOf")
	require.True(t, ok)
	assert.Equal(t, []string{"foo.de", "foo.it"}, again)
}

func TestGetAll(t *testing.T) {
	t.Parallel()

	r := bytes.NewReader([]byte(`[core]
	foo = bar
	foo = zab
	foo = 123
`))

	c := ParseConfig(r)
	require.NotNil(t, c)
	vs, found := c.GetAll("core.foo")
	assert.True(t, found)
	assert.Equal(t, []string{"bar", "zab", "123"}, vs)

	require.NoError(t, c.Set("core.foo", "456"))
	vs, found = c.GetAll("core.foo")
	assert.True(t, found)
	assert.Equal(t, []string{"456", "zab", "123"}, vs)

	assert.Equal(t, `[core]
	foo = 456
	foo = zab
	foo = 123
`, c.raw.String())
}

func TestSubsection(t *testing.T) {
	t.Parallel()

	in := `[core]
	showsafecontent = true
	readonly = true
[aliases "subsection with spaces"]
	foo = bar
`
	c := ParseConfig(strings.NewReader(in))
	c.NoWrites = true

	assert.Equal(t, []string{"bar"}, c.vars["aliases.subsection with spaces.foo"])
}

func TestParseSection(t *testing.T) {
	t.Parallel()

	for in, out := range map[string]struct {
		section string
		subs    string
		skip    bool
	}{
		`[aliases]`: {
			section: "aliases",
		},
		`[aliases "subsection"]`: {
			section: "aliases",
			subs:    "subsection",
		},
		`[aliases "subsection with spaces"]`: {
			section: "aliases",
			subs:    "subsection with spaces",
		},
		`[aliases "subsection with spaces and \" \t \0 escapes"]`: {
			section: "aliases",
			subs:    `subsection with spaces and " t 0 escapes`,
		},
	} {
		section, subsection, skip := parseSectionHeader(in)
		assert.Equal(t, out.section, section, in)
		assert.Equal(t, out.subs, subsection, in)
		assert.Equal(t, out.skip, skip, in)
	}
}

func TestInsertMultiple(t *testing.T) {
	t.Parallel()

	c := &Config{
		NoWrites: true,
	}

	updates := map[string]string{
		"foo.bar":     "baz",
		"core.show":   "true",
		"core.noshow": "true",
	}

	for _, k := range set.SortedKeys(updates) {
		v := updates[k]
		require.NoError(t, c.insertValue(k, v))
	}

	assert.Equal(t, `[core]
	show = true
	noshow = true
[foo]
	bar = baz
`, c.raw.String())
}

func TestRewriteRaw(t *testing.T) {
	t.Parallel()

	in := `[core]
	autoimport = true
	readonly = true
[mounts]
	path = /tmp/foo
`
	c := ParseConfig(strings.NewReader(in))
	c.NoWrites = true

	updates := map[string]string{
		"foo.bar":          "baz",
		"mounts.readonly":  "true",
		"show.safecontent": "false",
		"core.autoimport":  "false",
	}
	for _, k := range set.SortedKeys(updates) {
		v := updates[k]
		require.NoError(t, c.Set(k, v))
	}

	assert.Equal(t, `[core]
	autoimport = false
	readonly = true
[mounts]
	readonly = true
	path = /tmp/foo
[foo]
	bar = baz
[show]
	safecontent = false
`, c.raw.String())
}

func TestUnsetLeavesEmptySection(t *testing.T) {
	t.Parallel()

	in := `[core]
	showsafecontent = true
	readonly = true
[mounts]
	path = /tmp/foo
[foo]
	bar = baz
`
	c := ParseConfig(strings.NewReader(in))
	c.NoWrites = true

	require.NoError(t, c.Unset("core.readonly"))
	assert.Equal(t, `[core]
	showsafecontent = true
[mounts]
	path = /tmp/foo
[foo]
	bar = baz
`, c.raw.String())

	// should not exist
	require.NoError(t, c.Unset("foo.bla"))

	require.NoError(t, c.Unset("foo.bar"))
	assert.Equal(t, `[core]
	showsafecontent = true
[mounts]
	path = /tmp/foo
[foo]
`, c.raw.String())

	// the now empty section can be pruned
	require.NoError(t, c.PruneEmptySections())
	assert.Equal(t, `[core]
	showsafecontent = true
[mounts]
	path = /tmp/foo
`, c.raw.String())
}

func TestUnsetSection(t *testing.T) {
	t.Parallel()

	in := `# preamble
[core]
	showsafecontent = true
	readonly = true
[remote "origin"]
	url = https://example.com/origin
	fetch = +refs/heads/*:refs/remotes/origin/*
[remote "github"]
	url = https://github.com/gopasspw/gopass
[foo]
	bar = baz
`
	tests := []struct {
		name    string
		section string
		want    string
	}{
		{
			name:    "simple section",
			section: "foo",
			want: `# preamble
[core]
	showsafecontent = true
	readonly = true
[remote "origin"]
	url = https://example.com/origin
	fetch = +refs/heads/*:refs/remotes/origin/*
[remote "github"]
	url = https://github.com/gopasspw/gopass
`,
		},
		{
			name:    "subsection",
			section: "remote.origin",
			want: `# preamble
[core]
	showsafecontent = true
	readonly = true
[remote "github"]
	url = https://github.com/gopasspw/gopass
[foo]
	bar = baz
`,
		},
		{
			name:    "header form",
			section: `[remote "github"]`,
			want: `# preamble
[core]
	showsafecontent = true
	readonly = true
[remote "origin"]
	url = https://example.com/origin
	fetch = +refs/heads/*:refs/remotes/origin/*
[foo]
	bar = baz
`,
		},
		{
			name:    "case insensitive section",
			section: "CORE",
			want: `# preamble
[remote "origin"]
	url = https://example.com/origin
	fetch = +refs/heads/*:refs/remotes/origin/*
[remote "github"]
	url = https://github.com/gopasspw/gopass
[foo]
	bar = baz
`,
		},
		{
			name:    "case sensitive subsection",
			section: "remote.ORIGIN",
			want: `# preamble
[core]
	showsafecontent = true
	readonly = true
[remote "origin"]
	url = https://example.com/origin
	fetch = +refs/heads/*:refs/remotes/origin/*
[remote "github"]
	url = https://github.com/gopasspw/gopass
[foo]
	bar = baz
`,
		},
		{
			name:    "nonexistent section",
			section: "doesnotexist",
			want:    in,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := ParseConfig(strings.NewReader(in))
			c.NoWrites = true

			require.NoError(t, c.UnsetSection(tc.section))
			assert.Equal(t, tc.want, c.raw.String())

			// the keys of the removed section must be gone from vars, too
			for _, k := range c.Keys() {
				s, sub, _ := splitKey(k)
				wSection, wSubsection, ok := splitSection(tc.section)
				require.True(t, ok)
				assert.False(t, strings.EqualFold(s, wSection) && sub == wSubsection, k)
			}
		})
	}
}

func TestUnsetSectionErrors(t *testing.T) {
	t.Parallel()

	c := ParseConfig(strings.NewReader("[core]\n\tfoo = bar\n"))
	c.NoWrites = true

	require.ErrorIs(t, c.UnsetSection(""), ErrInvalidKey)
	require.ErrorIs(t, c.UnsetSection("[]"), ErrInvalidKey)

	// readonly configs are not modified
	c.readonly = true
	require.NoError(t, c.UnsetSection("core"))
	assert.Equal(t, "[core]\n\tfoo = bar\n", c.raw.String())
}

func TestPruneEmptySections(t *testing.T) {
	t.Parallel()

	in := `# preamble
[core]
	showsafecontent = true
[empty]
[empty "sub"]
	# a comment that must survive
[foo]
	bar = baz
`
	c := ParseConfig(strings.NewReader(in))
	c.NoWrites = true

	require.NoError(t, c.PruneEmptySections())
	assert.Equal(t, `# preamble
[core]
	showsafecontent = true
	# a comment that must survive
[foo]
	bar = baz
`, c.raw.String())

	// pruning again is a no-op
	require.NoError(t, c.PruneEmptySections())
	assert.Equal(t, `# preamble
[core]
	showsafecontent = true
	# a comment that must survive
[foo]
	bar = baz
`, c.raw.String())

	// readonly configs are not modified
	c.readonly = true
	require.NoError(t, c.PruneEmptySections())
	assert.Equal(t, `# preamble
[core]
	showsafecontent = true
	# a comment that must survive
[foo]
	bar = baz
`, c.raw.String())
}

func TestPruneEmptySectionsAllEmpty(t *testing.T) {
	t.Parallel()

	c := ParseConfig(strings.NewReader("[empty]\n[alsoempty]\n"))
	c.NoWrites = true

	require.NoError(t, c.PruneEmptySections())
	assert.Empty(t, c.raw.String())
}

func TestNewFromMap(t *testing.T) {
	t.Parallel()

	tc := map[string]string{
		"core.foo":     "bar",
		"core.pager":   "false",
		"core.timeout": "10",
	}

	cfg := NewFromMap(tc)
	for k, v := range tc {
		assert.Equal(t, []string{v}, cfg.vars[k])
	}

	assert.True(t, cfg.IsSet("core.foo"))
	assert.False(t, cfg.IsSet("core.bar"))
	require.NoError(t, cfg.Unset("core.foo"))
	assert.True(t, cfg.IsSet("core.foo"))
}

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	td := t.TempDir()
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[core]
	int = 7
	string = foo
	bar = false`), 0o600))

	cfg, err := LoadConfig(fn)
	require.NoError(t, err)

	v, ok := cfg.Get("core.int")
	assert.True(t, ok)
	assert.Equal(t, "7", v)

	v, ok = cfg.Get("core.string")
	assert.True(t, ok)
	assert.Equal(t, "foo", v)

	v, ok = cfg.Get("core.bar")
	assert.True(t, ok)
	assert.Equal(t, "false", v)
}

func TestLoadConfigWithInclude(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		// this test is currently failing on windows.
		// skip it for now, but we should try to fix it.
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()
	fn := filepath.Join(td, "config")

	tdBar := t.TempDir()
	fnBar := path.Join(tdBar, "bar.config")

	require.NoError(t, os.WriteFile(fn, []byte(`[core]
	int = 7
	string = foo
	bar = false
  [include]
    path = foo.config
    path = foo.config`), 0o600))
	fnFoo := filepath.Join(td, "foo.config")

	require.NoError(t, os.WriteFile(fnFoo, []byte(fmt.Sprintf(`[core]
	int = 8
  [include]
    path = config
    path = %s`, fnBar)), 0o600))
	require.NoError(t, os.WriteFile(fnBar, []byte(`[core]
	int = 9`), 0o600))

	cfg, err := LoadConfig(fn)
	require.NoError(t, err)

	v, ok := cfg.Get("core.int")
	assert.True(t, ok)
	assert.Equal(t, "9", v)

	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "8", "9"}, vs)

	v, ok = cfg.Get("core.string")
	assert.True(t, ok)
	assert.Equal(t, "foo", v)

	v, ok = cfg.Get("core.bar")
	assert.True(t, ok)
	assert.Equal(t, "false", v)
}

func TestLoadFromEnv(t *testing.T) {
	tc := map[string]string{
		"core.foo":     "bar",
		"core.pager":   "false",
		"core.timeout": "10",
	}

	prefix := fmt.Sprintf("GPTEST%d", rand.Int31n(8192))

	i := 0
	for k, v := range tc {
		t.Setenv(fmt.Sprintf("%s_KEY_%d", prefix, i), k)
		t.Setenv(fmt.Sprintf("%s_VALUE_%d", prefix, i), v)
		i++
	}
	t.Setenv(fmt.Sprintf("%s_COUNT", prefix), strconv.Itoa(i))

	cfg := LoadConfigFromEnv(prefix)
	for k, v := range tc {
		got, ok := cfg.Get(k)
		assert.True(t, ok)
		assert.Equal(t, v, got)
	}
}

func TestGetPathsForNestedConfig(t *testing.T) {
	t.Setenv("HOME", "/home/user")
	tc := map[string][3]string{
		"relative": {"/home/user/config", "foo.config", "/home/user/foo.config"},
		"~":        {"/home/user/config", "~/foo.config", "/home/user/foo.config"},
		"absolute": {"/home/user/config", "/home/user/foo.config", "/home/user/foo.config"},
	}

	for _, v := range tc {
		got := getPathsForNestedConfig([]string{v[1]}, v[0])
		assert.Equal(t, []string{v[2]}, got)
	}
}

func TestMergeConfigs(t *testing.T) {
	t.Parallel()

	baseConfig := Config{path: "/home/user/config", NoWrites: true, readonly: true, raw: strings.Builder{}, vars: map[string][]string{"core.bar": {"1"}}}
	baseConfig.raw.WriteString("base")
	extensionConfig := Config{path: "/home/user/config.foo", NoWrites: false, readonly: false, raw: strings.Builder{}, vars: map[string][]string{"core.bar": {"2"}}}
	extensionConfig.raw.WriteString("foo")

	mergedConfig := mergeConfigs(&baseConfig, &extensionConfig)
	assert.NotSame(t, &baseConfig, mergedConfig)
	assert.NotSame(t, &baseConfig.raw, &mergedConfig.raw)
	assert.NotSame(t, &extensionConfig, mergedConfig)
	assert.NotSame(t, &extensionConfig.raw, &mergedConfig.raw)
	assert.Equal(t, baseConfig.NoWrites, mergedConfig.NoWrites)
	assert.Equal(t, baseConfig.readonly, mergedConfig.readonly)
	assert.Equal(t, baseConfig.path, mergedConfig.path)
	assert.Equal(t, map[string][]string{"core.bar": {"1", "2"}}, mergedConfig.vars)
}

func TestMultiInclude(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		// this test is currently failing on windows.
		// skip it for now, but we should try to fix it.
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[core]
	int = 7
	string = foo
	bar = false
  [include]
	path = foo.config`), 0o600))
	fnFoo := filepath.Join(td, "foo.config")
	require.NoError(t, os.WriteFile(fnFoo, []byte(`[core]
	int = 8
  [include]
	path = bar.config`), 0o600))
	fnBar := filepath.Join(td, "bar.config")
	require.NoError(t, os.WriteFile(fnBar, []byte(`[core]
	int = 9
  [include]
	path = baz.config`), 0o600))
	fnBaz := filepath.Join(td, "baz.config")
	require.NoError(t, os.WriteFile(fnBaz, []byte(`[core]
	int = 10`), 0o600))

	cfg, err := LoadConfig(fn)
	require.NoError(t, err)
	v, ok := cfg.Get("core.int")
	assert.True(t, ok)
	assert.Equal(t, "10", v)
	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "8", "9", "10"}, vs)
	v, ok = cfg.Get("core.string")
	assert.True(t, ok)
	assert.Equal(t, "foo", v)
	v, ok = cfg.Get("core.bar")
	assert.True(t, ok)
	assert.Equal(t, "false", v)
}

func TestIncludeWrite(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		// this test is currently failing on windows.
		// skip it for now, but we should try to fix it.
		t.Skip("Skipping test on non-linux OS")
	}

	td := t.TempDir()
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[core]
	int = 7
	string = foo
	bar = false
  [include]
	path = foo.config`), 0o600))
	fnFoo := filepath.Join(td, "foo.config")
	require.NoError(t, os.WriteFile(fnFoo, []byte(`[core]
	int = 8`), 0o600))

	cfg, err := LoadConfig(fn)
	require.NoError(t, err)

	require.NoError(t, cfg.Set("core.int", "9"))
	require.NoError(t, cfg.Set("core.string", "bar"))
	require.NoError(t, cfg.Set("core.bar", "true"))

	cfg, err = LoadConfig(fn)
	require.NoError(t, err)
	v, ok := cfg.Get("core.int")
	assert.True(t, ok)
	assert.Equal(t, "8", v)
	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"9", "8"}, vs)
	v, ok = cfg.Get("core.string")
	assert.True(t, ok)
	assert.Equal(t, "bar", v)
	v, ok = cfg.Get("core.bar")
	assert.True(t, ok)
	assert.Equal(t, "true", v)

	// Check if the config was written correctly
	expected := `[core]
	int = 9
	string = bar
	bar = true
  [include]
	path = foo.config
`

	actual, err := os.ReadFile(fn)
	require.NoError(t, err)
	assert.Equal(t, expected, string(actual))
}

func TestConditionalInclude(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		// this test is currently failing on windows.
		// skip it for now, but we should try to fix it.
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()

	// base config
	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, fmt.Appendf(nil, `[core]
	int = 7
	string = foo
	bar = false
  [includeIf "gitdir:/foo/bar/repo"]
	path = foo.config
  [includeIf "gitdir:%s/"]
    path = bar.config`, td), 0o600))

	// foo.config, should NOT be included
	fnFoo := filepath.Join(td, "foo.config")
	require.NoError(t, os.WriteFile(fnFoo, []byte(`[core]
	int = 8`), 0o600))

	// bar.config, should be included
	fnBar := filepath.Join(td, "bar.config")
	require.NoError(t, os.WriteFile(fnBar, fmt.Appendf(nil, `[core]
	int = 9
  [includeIf "gitdir:/foo/bar/repo"]
	path = baz.config
  [includeIf "gitdir:%s/"]
    path = zab.config`, td), 0o600))

	// baz.config, nested, should NOT be included
	fnBaz := filepath.Join(td, "baz.config")
	require.NoError(t, os.WriteFile(fnBaz, []byte(`[core]
	int = 10`), 0o600))

	// zab.config, nested, should be included
	fnZab := filepath.Join(td, "zab.config")
	require.NoError(t, os.WriteFile(fnZab, []byte(`[core]
	int = 11
	deep = rock`), 0o600))

	cfg, err := LoadConfigWithWorkdir(fn, td)
	require.NoError(t, err)
	v, ok := cfg.Get("core.int")
	assert.True(t, ok)
	assert.Equal(t, "11", v)
	vs, ok := cfg.GetAll("core.int")
	assert.True(t, ok)
	assert.Equal(t, []string{"7", "9", "11"}, vs)
	v, ok = cfg.Get("core.string")
	assert.True(t, ok)
	assert.Equal(t, "foo", v)
	v, ok = cfg.Get("core.deep")
	assert.True(t, ok)
	assert.Equal(t, "rock", v)
}

func TestUnescapeValue(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input    string
		expected string
	}{
		"no escape sequences": {
			input:    "plain text",
			expected: "plain text",
		},
		"newline escape": {
			input:    "line1\\nline2",
			expected: "line1\nline2",
		},
		"tab escape": {
			input:    "key\\tvalue",
			expected: "key\tvalue",
		},
		"backspace escape": {
			input:    "abc\\bdef",
			expected: "abc\bdef",
		},
		"double quote escape": {
			input:    "value with \\\"quotes\\\"",
			expected: `value with "quotes"`,
		},
		"backslash escape": {
			input:    "path\\\\of\\\\file",
			expected: "path\\of\\file",
		},
		"multiple escapes": {
			input:    "line1\\nline2\\tkey\\bvalue\\\"quoted\\\"\\\\path",
			expected: "line1\nline2\tkey\bvalue\"quoted\"\\path",
		},
		"invalid escape sequences": {
			input:    "invalid\\xescape",
			expected: "invalid\\xescape",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			result := unescapeValue(tc.input)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestConditionalIncludeOnBranchTrailingSlash(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on windows")
	}

	td := t.TempDir()

	fn := filepath.Join(td, "config")
	require.NoError(t, os.WriteFile(fn, []byte(`[includeIf "onbranch:feat/"]
	path = feat.config`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(td, "feat.config"), []byte(`[core]
	int = 9`), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(td, ".git"), 0o755))

	for branch, included := range map[string]bool{"feat/test": true, "feat/foo/bar": true, "feat": false, "main": false} {
		require.NoError(t, os.WriteFile(filepath.Join(td, ".git", "HEAD"), []byte("ref: refs/heads/"+branch), 0o644))

		cfg, err := LoadConfigWithWorkdir(fn, td)
		require.NoError(t, err)
		_, ok := cfg.Get("core.int")
		assert.Equal(t, included, ok, "branch %s", branch)
	}
}
