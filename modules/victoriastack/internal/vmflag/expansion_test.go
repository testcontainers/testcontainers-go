package vmflag

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExpansionLimits(t *testing.T) {
	env := map[string]string{"A": "%{B}", "B": "ok"}

	t.Run("nested and leaf substitutions", func(t *testing.T) {
		exp := expansion{env: env, substitutions: maxSubstitutions - 2}
		require.Equal(t, "ok", exp.value("%{A}"))
		require.Equal(t, "%{B}", exp.value("%{B}"))
	})
	t.Run("literal and substituted bytes", func(t *testing.T) {
		exp := expansion{env: env, bytesWritten: maxExpandedBytes - 4}
		require.Equal(t, "[ok]", exp.value("[%{A}]"))
		require.Equal(t, "%{B}", exp.value("%{B}"))
	})
	t.Run("discard partial output", func(t *testing.T) {
		exp := expansion{env: env, bytesWritten: maxExpandedBytes - 3}
		require.Equal(t, "[%{A}]", exp.value("[%{A}]"))
	})
	t.Run("branches share the remaining budget", func(t *testing.T) {
		exp := expansion{
			env:          map[string]string{"PAIR": "%{PART}%{PART}", "PART": "ok", "X": "x"},
			bytesWritten: maxExpandedBytes - 3,
		}
		require.Equal(t, "%{PAIR}", exp.value("%{PAIR}"))
		require.Equal(t, 3, exp.substitutions)

		// The first PART used two bytes, leaving one for later arguments.
		require.Equal(t, "%{PART}", exp.value("%{PART}"))
		require.Equal(t, "x", exp.value("%{X}"))
	})
}
