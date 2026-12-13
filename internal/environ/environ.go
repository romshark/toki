// Package environ reads environment variables from a list of "name=value"
// settings, as [os.Environ] returns them, which commands receive to keep
// them independent of the environment of the process.
package environ

import "strings"

// Lookup returns the value of the last setting of variable name in env,
// or "" for none.
func Lookup(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], name+"="); ok {
			return v
		}
	}
	return ""
}
