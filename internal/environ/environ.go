// Package environ looks up variables in an environment in the form of [os.Environ].
// Commands take it as a parameter instead of reading the environment of the process.
package environ

import "strings"

// Lookup returns the value of name in env, or "" if unset.
// Of duplicate settings the last wins, as in [os/exec.Cmd].
func Lookup(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], name+"="); ok {
			return v
		}
	}
	return ""
}
