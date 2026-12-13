package gitconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gopasspw/gopass/pkg/appdir"
	"github.com/gopasspw/gopass/pkg/debug"
	"github.com/gopasspw/gopass/pkg/set"
)

// Configs represents all git configuration files for a repository.
//
// Configs manages multiple Config objects from different scopes with a unified
// interface. It handles loading and merging configurations from multiple sourc with priority.
//
// Scope Priority (highest to lowest):
// 1. Environment variables (GIT_CONFIG_*)
// 2. Worktree-specific config (.git/config.worktree)
// 3. Local/repository config (.git/config)
// 4. Global/user config (~/.gitconfig)
// 5. System config (/etc/gitconfig)
// 6. Preset/built-in defaults
//
// Fields:
//   - Preset: Built-in default configuration (optional)
//   - system, global, local, worktree, env: Config objects for each scope
//   - workdir: Working directory (used to locate local and worktree configs)
//   - Name: Configuration set name (e.g., "git" or "gopass")
//   - SystemConfig, GlobalConfig, LocalConfig, WorktreeConfig: File paths
//   - EnvPrefix: Prefix for environment variables (e.g., "GIT_CONFIG")
//   - NoWrites: If true, prevents all writes to disk. It is propagated to the
//     global, local and worktree scopes on LoadAll. Individual scopes can be
//     overridden afterwards via Config.NoWrites, e.g. to allow writes to the
//     local config only. Changing NoWrites after LoadAll does not affect the
//     already loaded scopes; set Config.NoWrites on the scope instead.
//   - NoLocalIncludes: If true, disables [include] and [includeIf] directive
//     expansion when loading the repository-local and worktree config scopes.
//     It is propagated to the local and worktree Config instances during LoadAll.
//
// Usage:
//
//	cfg := New()
//	cfg.LoadAll(".")  // Load from current directory
//	value := cfg.Get("core.editor")  // Reads from all scopes
//	cfg.SetLocal("core.pager", "less")  // Write to local only
//
// To allow writes to a single scope only, override the scope's NoWrites flag:
//
//	cfg := New()
//	cfg.NoWrites = true
//	cfg.LoadAll(".")
//	if local, ok := cfg.Scope("local"); ok {
//	  local.NoWrites = false
//	}
//	cfg.SetLocal("core.pager", "less")  // persisted, other scopes stay untouched
type Configs struct {
	Preset   *Config
	system   *Config
	global   *Config
	local    *Config
	worktree *Config
	env      *Config
	workdir  string

	Name            string
	SystemConfig    string
	GlobalConfig    string
	LocalConfig     string
	WorktreeConfig  string
	EnvPrefix       string
	NoWrites        bool
	NoLocalIncludes bool
}

// New creates a new Configs instance with default configuration.
//
// The returned instance is not yet loaded. Call LoadAll() to load configurations.
//
// Default settings:
// - Name: "git"
// - SystemConfig: "/etc/gitconfig" (Unix) or auto-detected (Windows)
// - GlobalConfig: ".gitconfig" (relative to home, absolute paths are used as-is)
// - LocalConfig: "config" (relative to workdir)
// - WorktreeConfig: "config.worktree" (relative to workdir)
// - EnvPrefix: "GIT_CONFIG"
// - NoWrites: false (allows persisting changes)
//
// These settings can be customized before calling LoadAll():
//
//	cfg := New()
//	cfg.SystemConfig = "/etc/myapp/config"
//	cfg.EnvPrefix = "MYAPP_CONFIG"
//	cfg.LoadAll(".")
func New() *Configs {
	return &Configs{
		system: &Config{
			readonly: true,
		},
		global: &Config{
			path: globalConfigFile(name),
		},
		local:    &Config{},
		worktree: &Config{},
		env: &Config{
			NoWrites: true,
		},

		Name:           name,
		SystemConfig:   systemConfig,
		GlobalConfig:   globalConfig,
		LocalConfig:    localConfig,
		WorktreeConfig: worktreeConfig,
		EnvPrefix:      envPrefix,
	}
}

// Reload reloads all configuration files from disk.
//
// This is useful when configuration files have been modified externally.
// Uses the same workdir that was provided to the last LoadAll call.
func (cs *Configs) Reload() {
	cs.LoadAll(cs.workdir)
}

// String implements fmt.Stringer for debugging.
func (cs *Configs) String() string {
	return fmt.Sprintf("GitConfigs{Name: %s - Workdir: %s - Env: %s - System: %s - Global: %s - Local: %s - Worktree: %s}", cs.Name, cs.workdir, cs.EnvPrefix, cs.SystemConfig, cs.GlobalConfig, cs.LocalConfig, cs.WorktreeConfig)
}

// LoadAll loads all known configuration files from their configured locations.
//
// Behavior:
// - Loads configs from all scopes (system, global, local, worktree, env)
// - Missing or invalid files are silently ignored
// - Never returns an error (always returns &cs for chaining)
// - workdir is optional; if empty, local and worktree configs are not loaded
// - Processes include and includeIf directives
// - Merges all configs with proper scope priority
//
// Parameters:
// - workdir: Working directory (usually repo root) to locate local/worktree configs
//
// Example:
//
//	cfg := New()
//	cfg.LoadAll("/path/to/repo")
//	// Now ready to use Get, Set, etc.
func (cs *Configs) LoadAll(workdir string) *Configs {
	cs.workdir = workdir

	debug.Log("Loading gitconfigs for %s", cs.Name)

	// Collect the remote URLs of all scopes first. Git evaluates
	// hasconfig:remote.*.url conditions against the remote URLs of the whole
	// configuration, not just the file that contains the condition.
	remoteURLs := cs.collectRemoteURLs(workdir)

	// load the system config, if any
	if !isEnvBoolTrue(os.Getenv(cs.EnvPrefix + "_NOSYSTEM")) {
		sysPath := cs.systemConfigPath()
		c, err := loadConfigsWithRemoteURLs(sysPath, workdir, remoteURLs, false)
		if err != nil {
			debug.V(1).Log("[%s] failed to load system config: %s", cs.Name, err)
		} else {
			debug.V(1).Log("[%s] loaded system config from %s", cs.Name, sysPath)
			cs.system = c
			// the system config should generally not be written from gopass.
			// in almost any scenario gopass shouldn't have write access
			// and even if it does we shouldn't accidentially change it.
			// It's for operators and package mainatiners.
			cs.system.readonly = true
		}
	}

	// load the "global" (per user) config, if any
	cs.loadGlobalConfigsWithRemoteURLs(workdir, remoteURLs)

	localConfigPath, worktreeConfigPath := cs.resolveWorkdirConfigPaths(workdir)

	// load the local config, if any
	if workdir != "" {
		c, err := loadConfigsWithRemoteURLs(localConfigPath, workdir, remoteURLs, cs.NoLocalIncludes)
		if err != nil {
			debug.V(1).Log("[%s] failed to load local config from %s: %s", cs.Name, localConfigPath, err)
			// set the path just in case we want to modify / write to it later
			cs.local.path = localConfigPath
		} else {
			debug.V(1).Log("[%s] loaded local config from %s", cs.Name, localConfigPath)
			cs.local = c
		}
	}

	// load the worktree config, if any
	if workdir != "" {
		cs.loadWorktreeConfigWithRemoteURLs(worktreeConfigPath, workdir, remoteURLs)
	}

	// load any env vars
	cs.env = LoadConfigFromEnv(cs.EnvPrefix)

	cs.applyNoWrites()
	cs.applyNoLocalIncludes()

	return cs
}

func (cs *Configs) loadWorktreeConfigWithRemoteURLs(worktreeConfigPath, workdir string, remoteURLs []string) {
	if !cs.shouldLoadWorktree(workdir) {
		cs.worktree = &Config{
			path:       worktreeConfigPath,
			NoIncludes: cs.NoLocalIncludes,
		}

		return
	}

	c, err := loadConfigsWithRemoteURLs(worktreeConfigPath, workdir, remoteURLs, cs.NoLocalIncludes)
	if err != nil {
		debug.V(3).Log("[%s] failed to load worktree config from %s: %s", cs.Name, worktreeConfigPath, err)
		// set the path just in case we want to modify / write to it later
		cs.worktree.path = worktreeConfigPath

		return
	}

	debug.V(1).Log("[%s] loaded worktree config from %s", cs.Name, worktreeConfigPath)
	cs.worktree = c
}

func isEnvBoolTrue(val string) bool {
	v, ok := parseBoolValue(val)

	return ok && v
}

func (cs *Configs) systemConfigPath() string {
	if p := os.Getenv(cs.EnvPrefix + "_SYSTEM"); p != "" {
		return p
	}

	return cs.SystemConfig
}

// shouldLoadWorktree reports whether the worktree config file should be loaded.
// For Git repositories using the default config.worktree file, Git only reads
// config.worktree when extensions.worktreeConfig is enabled.
func (cs *Configs) shouldLoadWorktree(workdir string) bool {
	if cs.Name != name || cs.WorktreeConfig != worktreeConfig {
		return true
	}
	if gitDir, _ := resolveGitDir(workdir); gitDir == "" {
		return true
	}
	b, ok := cs.GetBool("extensions.worktreeConfig")

	return ok && b
}

func (cs *Configs) resolveWorkdirConfigPaths(workdir string) (localPath, worktreePath string) { //nolint:nonamedreturns
	if workdir == "" {
		return "", ""
	}
	localPath = filepath.Join(workdir, cs.LocalConfig)
	worktreePath = filepath.Join(workdir, cs.WorktreeConfig)

	if _, err := os.Stat(localPath); err == nil {
		return localPath, worktreePath
	}

	gitDir, commonDir := resolveGitDir(workdir)
	if gitDir != "" {
		if commonDir != "" {
			localPath = filepath.Join(commonDir, cs.LocalConfig)
		} else {
			localPath = filepath.Join(gitDir, cs.LocalConfig)
		}
		worktreePath = filepath.Join(gitDir, cs.WorktreeConfig)
	}

	return localPath, worktreePath
}

// collectRemoteURLs returns the remote URLs of all config scopes that are
// about to be loaded. It is used to evaluate hasconfig:remote.*.url
// conditional includes, which may reference a remote defined in a different
// scope than the one containing the condition.
//
// It returns nil if none of the scopes contains an include directive, since
// then no hasconfig condition can be present. When NoLocalIncludes is true,
// include directives inside local and worktree configs are never expanded.
func (cs *Configs) collectRemoteURLs(workdir string) []string {
	trustedPaths := make([]string, 0, 4)
	if !isEnvBoolTrue(os.Getenv(cs.EnvPrefix + "_NOSYSTEM")) {
		trustedPaths = append(trustedPaths, cs.systemConfigPath())
	}
	trustedPaths = append(trustedPaths, cs.globalConfigCandidates()...)

	var localPaths []string
	if workdir != "" {
		localPath, worktreePath := cs.resolveWorkdirConfigPaths(workdir)
		localPaths = []string{localPath, worktreePath}
	}

	checkPaths := trustedPaths
	if !cs.NoLocalIncludes {
		checkPaths = make([]string, 0, len(trustedPaths)+len(localPaths))
		checkPaths = append(checkPaths, trustedPaths...)
		checkPaths = append(checkPaths, localPaths...)
	}

	needed := false
	for _, p := range checkPaths {
		c, err := loadConfig(p)
		if err != nil {
			continue
		}
		if configNeedsRemoteURLs(c) {
			needed = true

			break
		}
	}
	if !needed {
		return nil
	}

	urls := make([]string, 0, 4)
	for _, p := range trustedPaths {
		urls = append(urls, collectRemoteURLs(p)...)
	}
	for _, p := range localPaths {
		if cs.NoLocalIncludes {
			if c, err := loadConfig(p); err == nil {
				urls = append(urls, remoteURLsFromConfig(c)...)
			}

			continue
		}
		urls = append(urls, collectRemoteURLs(p)...)
	}

	return urls
}

// applyNoWrites propagates the Configs-level NoWrites flag to the writable
// scopes. It is called at the end of LoadAll. Changing Configs.NoWrites after
// loading does not affect the already loaded scopes; set Config.NoWrites on
// the individual scope instead.
func (cs *Configs) applyNoWrites() {
	for _, cfg := range []*Config{cs.global, cs.local, cs.worktree} {
		if cfg != nil {
			cfg.NoWrites = cs.NoWrites
		}
	}
}

// applyNoLocalIncludes propagates the Configs-level NoLocalIncludes flag to
// the local and worktree scopes.
func (cs *Configs) applyNoLocalIncludes() {
	for _, cfg := range []*Config{cs.local, cs.worktree} {
		if cfg != nil {
			cfg.NoIncludes = cs.NoLocalIncludes
		}
	}
}

// globalConfigFile returns the path to the global (per-user) config file using XDG base directory spec.
//
// The defaultlocation is $XDG_CONFIG_HOME/<name>/config (typically ~/.config/git/config for Git).
// This follows the XDG Base Directory specification for user-specific configuration files.
func globalConfigFile(name string) string {
	// $XDG_CONFIG_HOME/git/config
	return filepath.Join(appdir.New(name).UserConfig(), "config")
}

// loadGlobalConfigs will try to load the per-user (Git calls them "global") configs.
// Since we might need to try different locations but only want to use the first one
// it's easier to handle this in its own method.
func (cs *Configs) loadGlobalConfigs() string {
	return cs.loadGlobalConfigsWithRemoteURLs(cs.workdir, nil)
}

// loadGlobalConfigsWithRemoteURLs is like loadGlobalConfigs but evaluates
// hasconfig:remote.*.url conditional includes against the given remote URLs.
// If remoteURLs is nil they are collected from the global config candidates.
func (cs *Configs) loadGlobalConfigsWithRemoteURLs(workdir string, remoteURLs []string) string {
	locs := cs.globalConfigCandidates()

	if remoteURLs == nil {
		for _, p := range locs {
			remoteURLs = append(remoteURLs, collectRemoteURLsIfNeeded(p)...)
		}
	}

	// if we already have a global config we can just reload it instead of trying all locations
	if !cs.global.IsEmpty() {
		if p := cs.global.path; p != "" {
			debug.V(1).Log("[%s] reloading existing global config from %s", cs.Name, p)
			cfg, err := loadConfigsWithRemoteURLs(p, workdir, remoteURLs, false)
			if err != nil {
				debug.V(1).Log("[%s] failed to reload global config from %s", cs.Name, p)
			} else {
				cs.global = cfg

				return p
			}
		}
	}

	debug.V(1).Log("[%s] trying to find global configs in %v", cs.Name, locs)
	for _, p := range locs {
		cfg, err := loadConfigsWithRemoteURLs(p, workdir, remoteURLs, false)
		if err != nil {
			debug.V(1).Log("[%s] failed to load global config from %s: %s", cs.Name, p, err)

			continue
		}

		debug.V(1).Log("[%s] loaded global config from %s", cs.Name, p)
		cs.global = cfg

		return p
	}

	debug.V(1).Log("[%s] no global config found", cs.Name)

	// set the path to the default one in case we want to write to it (create it) later
	cs.global = &Config{
		path: cs.globalConfigWritePath(),
	}

	return ""
}

// globalConfigCandidates returns the locations of the per-user (global) config
// in decreasing order of priority.
//
// An absolute GlobalConfig is used as-is and takes precedence over the XDG
// location, mirroring git which stops considering the XDG location once
// GIT_CONFIG_GLOBAL is set. A relative GlobalConfig, such as the default
// ".gitconfig", is resolved below the user's home directory and only tried
// after the XDG location.
func (cs *Configs) globalConfigCandidates() []string {
	if p := os.Getenv(cs.EnvPrefix + "_GLOBAL"); p != "" {
		return []string{p}
	}

	xdgConfig := globalConfigFile(cs.Name)

	if cs.GlobalConfig == "" {
		return []string{xdgConfig}
	}

	if filepath.IsAbs(cs.GlobalConfig) {
		return []string{cs.GlobalConfig}
	}

	return []string{xdgConfig, filepath.Join(appdir.UserHome(), cs.GlobalConfig)}
}

// globalConfigWritePath returns the location for a new global config if none
// exists yet. An absolute GlobalConfig is the write target, so a default file
// at the XDG location cannot shadow it on later runs.
func (cs *Configs) globalConfigWritePath() string {
	if p := os.Getenv(cs.EnvPrefix + "_GLOBAL"); p != "" {
		return p
	}
	if filepath.IsAbs(cs.GlobalConfig) {
		return cs.GlobalConfig
	}

	return globalConfigFile(cs.Name)
}

// HasGlobalConfig indicates if a per-user config can be found.
//
// Returns true if a global config file exists at one of the configured locations.
func (cs *Configs) HasGlobalConfig() bool {
	return cs.loadGlobalConfigs() != ""
}

// scopesByPriority returns all non-nil config scopes in decreasing priority.
func (cs *Configs) scopesByPriority() []*Config {
	out := make([]*Config, 0, 6)
	for _, cfg := range []*Config{
		cs.env,
		cs.worktree,
		cs.local,
		cs.global,
		cs.system,
		cs.Preset,
	} {
		if cfg != nil {
			out = append(out, cfg)
		}
	}

	return out
}

// Scope returns the Config object for the given scope, or false if the scope
// is unknown. The returned Config is the live config of that scope, i.e.
// changes made through it (Set, Unset) affect the Configs as a whole. Use it
// to iterate the keys and values of a single scope:
//
//	local, ok := cfg.Scope("local")
//	if ok {
//	  for key, values := range local.Entries() {
//	    fmt.Printf("%s: %v\n", key, values)
//	  }
//	}
//
// Valid scopes (case-insensitive) are: env, worktree, local, global, system
// and preset. They match the scopes accepted by GetFrom. Note that a Scope may
// be non-nil but not yet loaded, e.g. when LoadAll has not been called.
func (cs *Configs) Scope(name string) (*Config, bool) {
	switch strings.ToLower(name) {
	case "env":
		return cs.env, cs.env != nil
	case "worktree":
		return cs.worktree, cs.worktree != nil
	case "local":
		return cs.local, cs.local != nil
	case "global":
		return cs.global, cs.global != nil
	case "system":
		return cs.system, cs.system != nil
	case "preset":
		return cs.Preset, cs.Preset != nil
	default:
		debug.V(3).Log("[%s] unknown config scope %s", cs.Name, name)

		return nil, false
	}
}

// Get returns the value for the given key from the first scope that contains it.
//
// Lookup Order (by scope priority):
// 1. Environment variables (GIT_CONFIG_*)
// 2. Worktree config (.git/config.worktree)
// 3. Local config (.git/config)
// 4. Global config (~/.gitconfig)
// 5. System config (/etc/gitconfig)
// 6. Preset/defaults
//
// The search stops at the first scope that has the key. Earlier scopes override later ones.
//
// Returns the value as a string. For keys with multiple values, returns the last one
// (matching canonical `git config --get` semantics).
// Returns empty string if key not found in any scope.
//
// Example:
//
//	editor := cfg.Get("core.editor")
//	if editor != "" {
//	  fmt.Printf("Using editor: %s\n", editor)
//	}
func (cs *Configs) Get(key string) string {
	for _, cfg := range cs.scopesByPriority() {
		if v, found := cfg.Get(key); found {
			return v
		}
	}

	debug.V(3).Log("[%s] no value for %s found", cs.Name, key)

	return ""
}

// GetBool returns the boolean value for the given key from the highest-priority
// scope that contains it, evaluated according to `git config --type=bool`.
func (cs *Configs) GetBool(key string) (bool, bool) {
	for _, cfg := range cs.scopesByPriority() {
		if cfg.IsSet(key) {
			return cfg.GetBool(key)
		}
	}

	return false, false
}

// GetInt returns the integer value for the given key from the highest-priority
// scope that contains it, evaluated according to `git config --type=int`.
func (cs *Configs) GetInt(key string) (int64, bool) {
	for _, cfg := range cs.scopesByPriority() {
		if cfg.IsSet(key) {
			return cfg.GetInt(key)
		}
	}

	return 0, false
}

// GetPath returns the path value for the given key from the highest-priority
// scope that contains it, expanding leading `~/` to the user's home directory
// according to `git config --type=path`.
func (cs *Configs) GetPath(key string) (string, bool) {
	for _, cfg := range cs.scopesByPriority() {
		if cfg.IsSet(key) {
			return cfg.GetPath(key)
		}
	}

	return "", false
}

// GetAll returns all values for the given key across all configuration scopes
// in order of increasing priority (system, global, local, worktree, env),
// matching `git config --get-all` semantics. If the key is not found in any of
// those scopes, it falls back to Preset.
//
// Returns nil if key not found in any scope.
func (cs *Configs) GetAll(key string) []string {
	var all []string
	for _, cfg := range []*Config{
		cs.system,
		cs.global,
		cs.local,
		cs.worktree,
		cs.env,
	} {
		if cfg == nil {
			continue
		}
		if vs, found := cfg.GetAll(key); found {
			all = append(all, vs...)
		}
	}
	if len(all) > 0 {
		return all
	}
	if cs.Preset != nil {
		if vs, found := cs.Preset.GetAll(key); found {
			return vs
		}
	}

	debug.V(3).Log("[%s] no value for %s found", cs.Name, key)

	return nil
}

// GetFrom returns the value for the given key from the given scope. Valid scopes are:
// env, worktree, local, global, system and preset.
func (cs *Configs) GetFrom(key string, scope string) (string, bool) {
	cfg, ok := cs.Scope(scope)
	if !ok {
		debug.V(3).Log("[%s] unknown config scope %s for key %s", cs.Name, scope, key)

		return "", false
	}

	return cfg.Get(key)
}

// GetGlobal specifically asks the per-user (global) config for a key.
//
// This bypasses the scope priority and only reads from the global config.
// Useful when you specifically want settings from ~/.gitconfig.
//
// Returns empty string if the key is not found in the global config.
//
// Example:
//
//	name, _ := cfg.GetGlobal("user.name")
func (cs *Configs) GetGlobal(key string) string {
	if cs.global == nil {
		return ""
	}

	if v, found := cs.global.Get(key); found {
		return v
	}

	debug.V(3).Log("[%s] no value for %s found", cs.Name, key)

	return ""
}

// GetLocal specifically asks the per-directory (local) config for a key.
//
// This bypasses the scope priority and only reads from the local config (.git/config).
// Useful when you specifically want settings from the repository's config.
//
// Returns empty string if the key is not found in the local config.
//
// Example:
//
//	url, _ := cfg.GetLocal("remote.origin.url")
func (cs *Configs) GetLocal(key string) string {
	if cs.local == nil {
		return ""
	}

	if v, found := cs.local.Get(key); found {
		return v
	}

	debug.V(3).Log("[%s] no value for %s found", cs.Name, key)

	return ""
}

// IsSet returns true if this key is set in any of our configs.
func (cs *Configs) IsSet(key string) bool {
	for _, cfg := range cs.scopesByPriority() {
		if cfg.IsSet(key) {
			return true
		}
	}

	return false
}

// SetLocal sets (or adds) a key only in the per-directory (local) config.
func (cs *Configs) SetLocal(key, value string) error {
	if cs.workdir == "" {
		return ErrWorkdirNotSet
	}
	localPath, _ := cs.resolveWorkdirConfigPaths(cs.workdir)
	if cs.local == nil {
		cs.local = &Config{
			path: localPath,
		}
	}
	if cs.local.path == "" {
		cs.local.path = localPath
	}

	return cs.local.Set(key, value)
}

// AddLocal appends a new value for a key in the per-directory (local) config.
func (cs *Configs) AddLocal(key, value string) error {
	if cs.workdir == "" {
		return ErrWorkdirNotSet
	}
	localPath, _ := cs.resolveWorkdirConfigPaths(cs.workdir)
	if cs.local == nil {
		cs.local = &Config{
			path: localPath,
		}
	}
	if cs.local.path == "" {
		cs.local.path = localPath
	}

	return cs.local.Add(key, value)
}

// SetGlobal sets (or adds) a key only in the per-user (global) config.
func (cs *Configs) SetGlobal(key, value string) error {
	if cs.global == nil {
		cs.global = &Config{
			path: cs.globalConfigWritePath(),
		}
	}

	return cs.global.Set(key, value)
}

// AddGlobal appends a new value for a key in the per-user (global) config.
func (cs *Configs) AddGlobal(key, value string) error {
	if cs.global == nil {
		cs.global = &Config{
			path: cs.globalConfigWritePath(),
		}
	}

	return cs.global.Add(key, value)
}

// SetEnv sets (or adds) a key in the per-process (env) config. Useful
// for persisting flags during the invocation.
func (cs *Configs) SetEnv(key, value string) error {
	if cs.env == nil {
		cs.env = &Config{
			NoWrites: true,
		}
	}

	return cs.env.Set(key, value)
}

// UnsetLocal deletes a key from the local config.
func (cs *Configs) UnsetLocal(key string) error {
	if cs.local == nil {
		return nil
	}

	return cs.local.Unset(key)
}

// UnsetGlobal deletes a key from the global config.
func (cs *Configs) UnsetGlobal(key string) error {
	if cs.global == nil {
		return nil
	}

	return cs.global.Unset(key)
}

// UnsetSectionLocal deletes a whole section, including all of its keys, from
// the local config. See Config.UnsetSection for the accepted section formats.
func (cs *Configs) UnsetSectionLocal(section string) error {
	if cs.local == nil {
		return nil
	}

	return cs.local.UnsetSection(section)
}

// UnsetSectionGlobal deletes a whole section, including all of its keys, from
// the global config. See Config.UnsetSection for the accepted section formats.
func (cs *Configs) UnsetSectionGlobal(section string) error {
	if cs.global == nil {
		return nil
	}

	return cs.global.UnsetSection(section)
}

// PruneEmptySections removes all sections without any keys from all writable
// scopes and persists the result. Read-only scopes (system, env, preset) are
// skipped. Scopes with NoWrites set are pruned in memory only, like Write they
// are not persisted.
//
// See Config.PruneEmptySections for details.
func (cs *Configs) PruneEmptySections() error {
	for _, cfg := range []*Config{cs.worktree, cs.local, cs.global} {
		if cfg == nil || cfg.readonly {
			continue
		}

		if err := cfg.PruneEmptySections(); err != nil {
			return err
		}
	}

	return nil
}

// Write persists all writable scopes to disk.
//
// Set and Unset already write to disk implicitly, so Write is mainly useful to
// persist changes made while a scope's NoWrites was set, or to retry a failed
// write. Read-only scopes (system, env, preset) are skipped, as are scopes
// with NoWrites set.
//
// Example:
//
//	cfg := gitconfig.New()
//	cfg.NoWrites = true
//	cfg.LoadAll(".")
//	cfg.SetLocal("core.pager", "less") // in memory only
//	if local, ok := cfg.Scope("local"); ok {
//	  local.NoWrites = false
//	}
//	if err := cfg.Write(); err != nil { // persist the local change
//	  log.Fatal(err)
//	}
func (cs *Configs) Write() error {
	for _, cfg := range []*Config{cs.worktree, cs.local, cs.global} {
		if cfg == nil || cfg.readonly {
			continue
		}

		if err := cfg.Write(); err != nil {
			return err
		}
	}

	return nil
}

// Sort reorders the sections and keys of all writable scopes according to
// opts and persists the result. Read-only scopes (system, env, preset) are
// skipped. Scopes with NoWrites set are reordered in memory only, like Write
// they are not persisted.
//
// See Config.Sort for the available options.
//
// Example:
//
//	cfg := gitconfig.New()
//	cfg.LoadAll(".")
//	if err := cfg.Sort(gitconfig.SortOptions{GroupSections: true, SortKeys: true}); err != nil {
//	  log.Fatal(err)
//	}
func (cs *Configs) Sort(opts SortOptions) error {
	for _, cfg := range []*Config{cs.worktree, cs.local, cs.global} {
		if cfg == nil || cfg.readonly {
			continue
		}

		if err := cfg.Sort(opts); err != nil {
			return err
		}
	}

	return nil
}

// Format normalizes the layout of all writable scopes according to opts and
// persists the result. Read-only scopes (system, env, preset) are skipped.
// Scopes with NoWrites set are formatted in memory only, like Write they are
// not persisted.
//
// See Config.Format for the available options.
//
// Example:
//
//	cfg := gitconfig.New()
//	cfg.LoadAll(".")
//	if err := cfg.Format(gitconfig.FormatOptions{
//	  TrimTrailingWhitespace: true,
//	  CollapseBlankLines:     true,
//	}); err != nil {
//	  log.Fatal(err)
//	}
func (cs *Configs) Format(opts FormatOptions) error {
	for _, cfg := range []*Config{cs.worktree, cs.local, cs.global} {
		if cfg == nil || cfg.readonly {
			continue
		}

		if err := cfg.Format(opts); err != nil {
			return err
		}
	}

	return nil
}

// Keys returns a list of all keys from all available scopes. Every key has section and possibly
// a subsection. They are separated by dots. The subsection itself may contain dots. The final
// key name and the section MUST NOT contain dots.
//
// Examples
//   - remote.gist.gopass.pw.path -> section: remote, subsection: gist.gopass.pw, key: path
//   - core.timeout -> section: core, key: timeout
func (cs *Configs) Keys() []string {
	keys := make([]string, 0, 128)

	for _, cfg := range cs.scopesByPriority() {
		keys = append(keys, cfg.Keys()...)
	}

	return set.Sorted(keys)
}

// List returns all keys matching the given prefix. The prefix can be empty,
// then this is identical to Keys().
func (cs *Configs) List(prefix string) []string {
	return set.SortedFiltered(cs.Keys(), func(k string) bool {
		return strings.HasPrefix(k, prefix)
	})
}

// ListSections returns a sorted list of all sections.
func (cs *Configs) ListSections() []string {
	return set.Sorted(set.Apply(cs.Keys(), func(k string) string {
		section, _, _ := splitKey(k)

		return section
	}))
}

// ListSubsections returns a sorted list of all subsections
// in the given section.
func (cs *Configs) ListSubsections(wantSection string) []string {
	return listSubsectionsFromKeys(cs.Keys(), wantSection)
}

// ListSubsectionsFrom returns a sorted, deduplicated list of all subsections
// in the given section, restricted strictly to the named scopes.
// Valid scope names (case-insensitive) match Scope: env, worktree, local,
// global, system, and preset. Unknown or unloaded scopes are ignored.
func (cs *Configs) ListSubsectionsFrom(wantSection string, scopes ...string) []string {
	keys := make([]string, 0, 64)
	for _, scope := range scopes {
		cfg, ok := cs.Scope(scope)
		if !ok {
			continue
		}
		keys = append(keys, cfg.Keys()...)
	}

	return listSubsectionsFromKeys(keys, wantSection)
}

func listSubsectionsFromKeys(keys []string, wantSection string) []string {
	want := strings.ToLower(wantSection)

	// apply extracts the subsection and matches it to the empty string
	// if it doesn't belong to the section we're looking for. Then the
	// filter func filters out any empty string.
	return set.SortedFiltered(set.Apply(keys, func(k string) string {
		section, subsection, _ := splitKey(k)
		if section != want {
			return ""
		}

		return subsection
	}), func(s string) bool {
		return s != ""
	})
}

// KVList returns a list of all keys and values matching the given prefix.
func (cs *Configs) KVList(prefix, sep string) []string {
	if sep == "" {
		sep = "="
	}
	keys := cs.List(prefix)
	kv := make([]string, 0, len(keys))
	for _, k := range keys {
		vs := cs.GetAll(k)
		for _, v := range vs {
			if v == "" {
				continue
			}
			kv = append(kv, fmt.Sprintf("%s%s%s", k, sep, v))
		}
	}

	sort.Strings(kv)

	return kv
}
