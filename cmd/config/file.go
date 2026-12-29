package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DEFAULT_CONFIG_FILE is the file "config default" and "config" use when no
// --file is passed. A value written there overrides config.yaml and every OS
// environment variable, but not settings.local.json, the vault or .env files.
const DEFAULT_CONFIG_FILE = "settings.json"

// LOCAL_SETTINGS_FILE is the layer-local override of the default JSON file.
// It is the last file the JSON loader merges, which makes it the natural home
// for ad-hoc overrides written from the CLI.
const LOCAL_SETTINGS_FILE = "settings.local.json"

// defaultConfigFiles is the set of file names the config command family
// (ConfigCmd, ConfigDefaultCmd) accept. It mirrors the files the config
// loaders actually read, so neither command can write a file config.Default()
// would never open.
//
// The vault files are deliberately absent: writing one means encrypting it,
// which needs a master password this command family never asks for. Use the
// vault command (cmd.VaultCmd) to change an encrypted value.
var defaultConfigFiles = []string{
	".env", ".env.local",
	"config.yaml", "config.local.yaml",
	"settings.json", "settings.local.json",
}

// configFilePrecedence is the order, lowest to highest, in which the loader
// chain merges files. A write to a file lower in the list can be overridden by
// every file above it. OS environment variables sit under the whole list, so
// they never override a write.
//
// Keep this in sync with config/config.go:loadAllConfigs and the per-loader
// MergeInConfig calls — any new file added there needs a slot here.
// The vault files are listed even though nothing here can write them: they
// shadow the JSON and YAML layers just the same, and a shadow warning that
// omitted them would understate what overrides a write.
var configFilePrecedence = []string{
	"config.yaml",
	"config.local.yaml",
	"settings.json",
	"settings.local.json",
	".env",
	".env.vault",
	".env.local.vault",
	".env.local",
}

// normalizeFile validates a file name against the set the config loaders read
// and returns the canonical spelling. Comparison is case-insensitive because
// the caller is typing a file name, not a viper key.
//
// An empty name resolves to fallback, which differs per caller: a mutation
// defaults to the highest-precedence local file, seeding a default to the
// shipped one. Passing it in keeps that choice at the call site instead of
// duplicating this function once per default.
func normalizeFile(file, fallback string) (string, error) {
	name := strings.TrimSpace(file)
	if name == "" {
		return fallback, nil
	}
	for _, known := range defaultConfigFiles {
		if strings.EqualFold(name, known) {
			return known, nil
		}
	}
	return "", fmt.Errorf("unsupported config file %q: expected one of %s",
		file, strings.Join(defaultConfigFiles, ", "))
}

// variantFiles lists the per-environment variants of name that exist in dir,
// sorted: settings.json matches settings.<env>.json, .env matches .env.<env>.
//
// <env> is a single segment, which keeps dated backups (.env.liva.bak.2026...)
// out. Also excluded: "local" (it belongs to the operator), "vault"
// (encrypted), "example" (a template) and anything starting with "bak". A
// .local file has no variants of its own.
func variantFiles(dir, name string) ([]string, error) {
	if strings.Contains(name, ".local") {
		return nil, nil
	}
	prefix, suffix := name+".", ""
	if fileFormat(name) != "env" {
		suffix = filepath.Ext(name)
		prefix = strings.TrimSuffix(name, suffix) + "."
	}

	entries, err := os.ReadDir(dir) // sorted by name
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}

	var variants []string
	for _, entry := range entries {
		rest, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || entry.IsDir() {
			continue
		}
		env, ok := strings.CutSuffix(rest, suffix)
		if !ok || env == "" || strings.Contains(env, ".") || strings.HasPrefix(env, "bak") {
			continue
		}
		switch env {
		case "local", "vault", "example":
			continue
		}
		variants = append(variants, entry.Name())
	}
	return variants, nil
}

// fileFormat reports the wire format of a config file by its name.
// Unknown names return ""; callers handle that as an error.
func fileFormat(name string) string {
	switch {
	case strings.HasPrefix(name, ".env"):
		return "env"
	case strings.HasSuffix(name, ".yaml"), strings.HasSuffix(name, ".yml"):
		return "yaml"
	case strings.HasSuffix(name, ".json"):
		return "json"
	}
	return ""
}

// higherPrecedenceFiles lists the supported files that would shadow a write
// to name. The list is in precedence order (lowest shadow first); the caller
// decides whether to surface one warning or all of them.
func higherPrecedenceFiles(name string) []string {
	idx := -1
	for i, n := range configFilePrecedence {
		if n == name {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil
	}
	out := make([]string, 0, len(configFilePrecedence)-idx-1)
	for _, n := range configFilePrecedence[idx+1:] {
		out = append(out, n)
	}
	return out
}

// envFlattenKey converts a dotted viper-style key into a flat env var name
// by joining segments with "_" and uppercasing. a.b.c becomes A_B_C; the
// result is the only thing .env can express, since .env has no notion of
// nesting.
func envFlattenKey(segments []string) string {
	return strings.ToUpper(strings.Join(segments, "_"))
}

// SupportedFiles returns the config file names any of this package's write
// operations accept, in declaration order. The slice is a copy: the catalog is
// package state and a caller building flag help text must not be able to
// reorder or truncate it.
func SupportedFiles() []string {
	return append([]string(nil), defaultConfigFiles...)
}
