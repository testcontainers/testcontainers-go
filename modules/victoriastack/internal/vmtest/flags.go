package vmtest

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/stretchr/testify/require"
)

// Flags returns the command-line flags listed on the "/flags" page of the
// component at endpoint, by name with the leading dash:
//
//	vmtest.Flags(t, endpoint)["-retentionPeriod"]
//
// The page lists the flags that were set explicitly, including those set to
// their default value. A flag that was not set is not in the map.
//
// The values are the ones the component parsed: a time.Duration flag set to
// "1m" is "1m0s", the items of an array flag such as "-storageNode" are
// joined with commas, and the value of a flag that holds a secret, such as
// "-remoteWrite.url", is "secret".
func Flags(t TestingT, endpoint string) map[string]string {
	t.Helper()

	page := Get(t, endpoint+"/flags")

	flags, err := parseFlags(page)
	require.NoError(t, err)

	return flags
}

// parseFlags parses a "/flags" page. It has one line per flag, -name="value",
// where the value is quoted like a Go string literal.
func parseFlags(page string) (map[string]string, error) {
	flags := map[string]string{}
	for line := range strings.Lines(page) {
		line = strings.TrimSuffix(line, "\n")

		name, quoted, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(name, "-") {
			return nil, fmt.Errorf("unexpected line on the /flags page: %q", line)
		}

		value, err := strconv.Unquote(quoted)
		if err != nil {
			return nil, fmt.Errorf("unexpected value on the /flags page: %q", line)
		}

		flags[name] = value
	}

	return flags, nil
}
