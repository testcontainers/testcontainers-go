package vmflag

import "strings"

// Set replaces all occurrences of a value flag before the end-of-options marker.
// flag includes the leading dash or dashes to use when writing the new argument.
func Set(cmd []string, flag, value string) []string {
	name := strings.TrimLeft(flag, "-")
	args := make([]string, 0, len(cmd)+1)
	for len(cmd) > 0 && cmd[0] != "--" {
		arg := cmd[0]
		cmd = cmd[1:]
		key, _, assigned := strings.Cut(arg, "=")
		if key != "-"+name && key != "--"+name {
			args = append(args, arg)
		} else if !assigned && len(cmd) > 0 && !strings.HasPrefix(cmd[0], "-") {
			cmd = cmd[1:]
		}
	}
	args = append(args, flag+"="+value)
	return append(args, cmd...)
}
