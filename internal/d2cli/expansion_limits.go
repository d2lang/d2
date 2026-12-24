package d2cli

import (
	"strconv"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/util-go/xmain"
)

// expansionLimit binds one compiler work limit to its CLI flag and
// environment variable.
type expansionLimit struct {
	env  string
	flag string
	help string
}

var expansionLimits = []expansionLimit{
	{"D2_MAX_VARIABLE_EXPANSION", "max-variable-expansion", "maximum work units for variable substitutions, imports, classes, connection arrays, and board inheritance. Zero uses the compiler defaults (65536 for substitutions and board inheritance, 1048576 for imports, classes, and connection arrays). A positive value sets one shared limit for all of them, so a value below 1048576 lowers the allowance for imports, classes, and connection arrays."},
	{"D2_MAX_GLOB_EXPANSION", "max-glob-expansion", "maximum work units for glob matching and materialization. Zero uses the compiler default (65536). A positive value overrides the limit for large trusted diagrams."},
	{"D2_MAX_GLOB_FIELDS", "max-glob-fields", "maximum number of fields globs may create. Zero uses the compiler default (10000). This limit is separate from --max-glob-expansion."},
}

func registerExpansionLimitFlags(ms *xmain.State) error {
	for _, limit := range expansionLimits {
		if _, err := ms.Opts.Int64(limit.env, limit.flag, "", 0, limit.help); err != nil {
			return err
		}
	}
	return nil
}

// expansionLimitOptions holds explicit compiler work limits. Zero keeps the
// compiler default; a positive value opts a large trusted diagram into a
// different limit.
type expansionLimitOptions struct {
	maxVariableExpansion int64
	maxGlobExpansion     int64
	maxGlobCreatedFields int64
}

func (o *expansionLimitOptions) targets() []*int64 {
	return []*int64{
		&o.maxVariableExpansion,
		&o.maxGlobExpansion,
		&o.maxGlobCreatedFields,
	}
}

func (o expansionLimitOptions) applyCompile(opts *d2lib.CompileOptions) {
	opts.MaxVariableExpansion = o.maxVariableExpansion
	opts.MaxGlobExpansion = o.maxGlobExpansion
	opts.MaxGlobCreatedFields = o.maxGlobCreatedFields
}

func (o expansionLimitOptions) applyCompiler(opts *d2compiler.CompileOptions) {
	opts.MaxVariableExpansion = o.maxVariableExpansion
	opts.MaxGlobExpansion = o.maxGlobExpansion
	opts.MaxGlobCreatedFields = o.maxGlobCreatedFields
}

// expansionLimitOptionsFromState reads the limits registered by
// registerExpansionLimitFlags and rejects negative values.
func expansionLimitOptionsFromState(ms *xmain.State) (expansionLimitOptions, error) {
	var opts expansionLimitOptions
	for i, target := range opts.targets() {
		limit := expansionLimits[i]
		// d2 serve compiles requests with the server's options, and tests
		// build those without the CLI flags. Missing flags keep the defaults.
		if ms.Opts == nil || ms.Opts.Flags.Lookup(limit.flag) == nil {
			continue
		}
		value, err := ms.Opts.Flags.GetInt64(limit.flag)
		if err != nil {
			return opts, err
		}
		if value < 0 {
			return opts, xmain.UsageErrorf("--%s must be non-negative", limit.flag)
		}
		*target = value
	}
	return opts, nil
}

// expansionLimitOptionsFromEnv reads the same limits from the environment for
// protocol servers such as d2 mcp, which parse their own flags.
func expansionLimitOptionsFromEnv(ms *xmain.State) (expansionLimitOptions, error) {
	var opts expansionLimitOptions
	for i, target := range opts.targets() {
		limit := expansionLimits[i]
		raw := ms.Env.Getenv(limit.env)
		if raw == "" {
			continue
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return opts, xmain.UsageErrorf(`invalid environment variable %s. Expected int64. Found "%s".`, limit.env, raw)
		}
		if value < 0 {
			return opts, xmain.UsageErrorf("%s must be non-negative", limit.env)
		}
		*target = value
	}
	return opts, nil
}
