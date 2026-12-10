// Package vmflag inspects and builds the command-line flags of the
// VictoriaMetrics components, so the module packages can check the final
// container request, e.g. that a required flag is set.
//
// Flag names are given without the leading dashes (e.g. "remoteWrite.url").
// The command-line forms accepted by the Go flag package are supported:
// "-name", "--name", "-name=value", "--name=value", and, for non-boolean
// flags, "-name value" and "--name value".
// Separate values starting with "-" are unsupported. Use "-name=-value" for those values.
package vmflag

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/container"

	"github.com/testcontainers/testcontainers-go"
)

const (
	// envflagEnable is the boolean flag that makes the VictoriaMetrics
	// components read the flags not set on the command line from
	// environment variables.
	envflagEnable = "envflag.enable"

	// envflagPrefix is the flag holding the prefix of those environment
	// variables.
	envflagPrefix = "envflag.prefix"
)

// AfterConfig checks the final command and environment before container creation.
// When a Docker config modifier is present, let it run first. A check may
// append command flags or update a wait strategy.
func AfterConfig(check testcontainers.CustomizeRequestOption) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		var checkErr error
		if modify := req.ConfigModifier; modify != nil {
			req.ConfigModifier = func(cfg *container.Config) {
				modify(cfg)
				effective := *req
				effective.Entrypoint = cfg.Entrypoint
				effective.Cmd = cfg.Cmd
				effective.Env = EnvMap(cfg.Env)
				checkErr = check(&effective)
				cfg.Cmd = effective.Cmd
			}
		} else {
			checkErr = check(req)
			if checkErr == nil || !req.Reuse {
				return checkErr
			}
		}
		// A pre-create hook can report a modifier error or reject a new
		// container while allowing reuse of an already configured one.
		return testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PreCreates: []testcontainers.ContainerRequestHook{
				func(context.Context, testcontainers.ContainerRequest) error { return checkErr },
			},
		})(req)
	}
}

// ValidateArgs checks the arguments supplied by the request in Docker order.
// Entrypoint arguments precede Cmd. Keep both fields intact for container creation.
func ValidateArgs(check testcontainers.CustomizeRequestOption) testcontainers.CustomizeRequestOption {
	return AfterConfig(func(req *testcontainers.GenericContainerRequest) error {
		effective := *req
		effective.Cmd = Args(req)
		return check(&effective)
	})
}

// Args returns entrypoint arguments followed by the command arguments in Docker order.
func Args(req *testcontainers.GenericContainerRequest) []string {
	if len(req.Entrypoint) > 1 {
		return slices.Concat(req.Entrypoint[1:], req.Cmd)
	}
	return req.Cmd
}

// EnvMap converts Docker's KEY=value entries to the environment used for flag lookup.
func EnvMap(entries []string) map[string]string {
	env := make(map[string]string, len(entries))
	for _, entry := range entries {
		if key, value, ok := strings.Cut(entry, "="); ok {
			env[key] = value
		}
	}
	return env
}

// QuoteArrayValue quotes a value of a VictoriaMetrics array flag (e.g.
// "-remoteWrite.url" or "-notifier.url") when needed. Array flags split
// unquoted values on commas and give a special meaning to quotes and
// brackets, so such values are double-quoted, which VictoriaMetrics unquotes
// with Go string literal rules. Other values are returned as is.
func QuoteArrayValue(v string) string {
	if strings.ContainsAny(v, `,"'[]{}`) {
		return strconv.Quote(v)
	}

	return v
}

// arguments returns the values of a named flag and reports whether it was
// explicitly present, including a trailing non-boolean flag missing its value.
func arguments(args []string, name string, boolean bool) ([]string, bool) {
	var values []string
	var present bool
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		n, ok := flagName(args[i])
		if !ok {
			continue
		}
		n, value, assigned := strings.Cut(n, "=")
		if n != name {
			continue
		}
		present = true
		if !assigned {
			switch {
			case boolean:
				value = "true"
			case i+1 < len(args) && !strings.HasPrefix(args[i+1], "-"):
				i++
				value = args[i]
			default:
				continue
			}
		}
		values = append(values, value)
	}
	return values, present
}

// Last returns the value of the last occurrence of the non-boolean flag with
// the given name in args, which is the value of a scalar flag, and reports
// whether the flag is set. A trailing "-name" without a value is ignored.
func Last(args []string, name string) (string, bool) {
	vals, _ := arguments(args, name, false)
	if len(vals) == 0 {
		return "", false
	}

	return vals[len(vals)-1], true
}

// expandedArgs expands environment placeholders in arguments
// before parsing flags, even when -envflag.enable is off. Empty arguments
// are discarded. Docker receives the original arguments unchanged.
func expandedArgs(req *testcontainers.GenericContainerRequest) []string {
	exp := expansion{env: req.Env}
	args := make([]string, 0, len(req.Cmd))
	for _, arg := range req.Cmd {
		if expanded := exp.value(arg); expanded != "" {
			args = append(args, expanded)
		}
	}
	return args
}

var placeholder = regexp.MustCompile(`%\{[^}]*\}`)

// HasPlaceholder reports whether value contains a VictoriaMetrics environment placeholder.
func HasPlaceholder(value string) bool {
	return placeholder.MatchString(value)
}

const (
	maxSubstitutions = 4096
	maxExpandedBytes = 1 << 20
)

// Share the work and output limits across arguments so flag inspection has bounded overhead.
type expansion struct {
	env           map[string]string
	substitutions int
	bytesWritten  int
}

// value leaves unknown or cyclic references intact. On exceeding either limit,
// return the original value so flag inspection never uses a partial expansion.
func (e *expansion) value(value string) string {
	if !strings.Contains(value, "%{") {
		return value
	}
	var result strings.Builder
	write := func(s string) bool {
		if len(s) > maxExpandedBytes-e.bytesWritten {
			return false
		}
		e.bytesWritten += len(s)
		result.WriteString(s)
		return true
	}
	visiting := make(map[string]bool)
	var resolve func(string) bool
	resolve = func(s string) bool {
		for {
			match := placeholder.FindStringIndex(s)
			if match == nil {
				return write(s)
			}
			if e.substitutions == maxSubstitutions || !write(s[:match[0]]) {
				return false
			}
			e.substitutions++
			token := s[match[0]:match[1]]
			s = s[match[1]:]
			key := token[2 : len(token)-1]
			replacement, ok := e.env[key]
			if !ok || visiting[key] {
				if !write(token) {
					return false
				}
				continue
			}
			visiting[key] = true
			if !resolve(replacement) {
				return false
			}
			delete(visiting, key)
		}
	}
	if !resolve(value) {
		return value
	}
	return result.String()
}

// ScalarValue returns the last command-line value of a scalar flag, including
// an explicit empty value, or its environment value when the flag is absent.
func ScalarValue(req *testcontainers.GenericContainerRequest, name string) string {
	if value, ok := Last(expandedArgs(req), name); ok {
		return value
	}
	return EnvValue(req, name)
}

// BoolEnabled reports whether the boolean flag with the given name is enabled
// in args, following the Go flag package rules: "-name" and "--name" enable
// it, and "-name=value" and "--name=value" set it to value, parsed with
// [strconv.ParseBool] (an invalid value disables it). The last occurrence
// wins. The "-name value" form does not exist for boolean flags.
func BoolEnabled(args []string, name string) bool {
	value, _ := boolValue(args, name)
	return value
}

func boolValue(args []string, name string) (bool, bool) {
	values, present := arguments(args, name, true)
	if !present {
		return false, false
	}
	enabled, _ := strconv.ParseBool(values[len(values)-1])
	return enabled, true
}

// RequestBoolEnabled reads a boolean flag from the final request. An
// explicit command-line value takes precedence over its environment variable.
func RequestBoolEnabled(req *testcontainers.GenericContainerRequest, name string) bool {
	if enabled, ok := boolValue(expandedArgs(req), name); ok {
		return enabled
	}
	enabled, _ := strconv.ParseBool(EnvValue(req, name))
	return enabled
}

// EnvValue returns the value of the environment variable of req that
// VictoriaMetrics reads the flag with the given name from, or an empty string
// when the "-envflag.enable" flag is not enabled in the command of req.
//
// As in VictoriaMetrics' lib/envflag, the variable is named after the flag
// with dots replaced by underscores, prefixed with the value of the
// "-envflag.prefix" flag, if any: e.g. "VM_remoteWrite_url" for the
// "remoteWrite.url" flag with "-envflag.prefix=VM_".
func EnvValue(req *testcontainers.GenericContainerRequest, name string) string {
	v, _ := lookupEnv(req, name)

	return v
}

// lookupEnv returns the value of the environment variable of req that
// VictoriaMetrics reads the flag with the given name from (see [EnvValue]),
// and reports whether that variable is present in req, even with an empty
// value: VictoriaMetrics' lib/envflag then sets the flag to an empty value.
// It returns "" and false when the "-envflag.enable" flag is not enabled in
// the command of req.
func lookupEnv(req *testcontainers.GenericContainerRequest, name string) (string, bool) {
	args := expandedArgs(req)
	if !BoolEnabled(args, envflagEnable) {
		return "", false
	}

	prefix, _ := Last(args, envflagPrefix)
	v, ok := req.Env[prefix+strings.ReplaceAll(name, ".", "_")]

	exp := expansion{env: req.Env}
	return exp.value(v), ok
}

// RequestArrayValues returns the items of the array flag with the given name
// in req: the items of every value of the flag on the command line when the
// command line sets the flag, since it then takes priority over the
// environment; otherwise, when "-envflag.enable" is enabled and the matching
// environment variable is present (see [EnvValue]), the items of its value.
// It returns nil when the flag is not set.
//
// Values are split on commas only: quotes and brackets are not interpreted.
// Empty items are kept: an empty value is one empty item, and so is a flag
// that the command line only sets with a trailing "-name" without a value.
func RequestArrayValues(req *testcontainers.GenericContainerRequest, name string) []string {
	if values, present := arguments(expandedArgs(req), name, false); present {
		// Every occurrence of the flag adds its items to the previous ones, as
		// if the values were joined with commas.
		return strings.Split(strings.Join(values, ","), ",")
	}

	if v, ok := lookupEnv(req, name); ok {
		return strings.Split(v, ",")
	}

	return nil
}

// IsSet reports whether the flag with the given name is set in req, either on
// the command line, in any form and with any value, including an empty one or
// "false" for a boolean flag, or, when "-envflag.enable" is enabled, as a
// non-empty environment variable (see [EnvValue]).
func IsSet(req *testcontainers.GenericContainerRequest, name string) bool {
	_, present := arguments(expandedArgs(req), name, false)
	return present || EnvValue(req, name) != ""
}

// HasValue reports whether the flag with the given name has a non-empty value
// in req: in one of its occurrences on the command line or, when
// "-envflag.enable" is enabled, in its environment variable (see
// [EnvValue]).
func HasValue(req *testcontainers.GenericContainerRequest, name string) bool {
	if values, present := arguments(expandedArgs(req), name, false); present {
		return slices.ContainsFunc(values, func(v string) bool { return v != "" })
	}

	return EnvValue(req, name) != ""
}

// flagName returns arg without its leading "-" or "--", and reports whether
// arg is a flag, i.e. starts with a dash.
func flagName(arg string) (string, bool) {
	if !strings.HasPrefix(arg, "-") {
		return "", false
	}

	return strings.TrimPrefix(arg[1:], "-"), true
}
