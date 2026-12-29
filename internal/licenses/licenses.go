// Package licenses reads and writes the file with the licenses
// of the third-party software in the binaries of Toki.
package licenses

import (
	"fmt"
	"strings"
)

// Type is what a component adds to the binaries.
type Type string

const (
	TypeAsset   Type = "asset" // A font, icons or data.
	TypeBrowser Type = "browser code"
	TypeGo      Type = "Go code"
)

// GoStandardLibrary names the component whose version is that of the Go toolchain,
// which the file leaves out.
const GoStandardLibrary = "Go standard library"

// Component is a piece of third-party software.
type Component struct {
	Name    string
	Version string // Empty if unknown.
	Type    Type
	License string // SPDX identifiers, as "MIT" or "BSD-3-Clause, MIT".
	Text    string // The license texts and notices.
}

// separator encloses the heading of a component.
var separator = strings.Repeat("=", 80) + "\n"

// Format returns the file that lists the components, which [Parse] reads.
func Format(all []Component) string {
	var b strings.Builder
	b.WriteString("THIRD-PARTY LICENSES\n\n" +
		"Toki and its editor include the following software.\n" +
		"The license of each follows below.\n\n")
	for _, c := range all {
		b.WriteString(strings.TrimSpace("- "+c.Name+" "+c.Version) + "\n")
	}
	for _, c := range all {
		fmt.Fprintf(&b, "\n%s%s\n", separator, c.Name)
		if c.Version != "" {
			fmt.Fprintf(&b, "Version: %s\n", c.Version)
		}
		fmt.Fprintf(&b, "Type: %s\nLicense: %s\n%s\n%s\n",
			c.Type, c.License, separator, c.Text)
	}
	return b.String()
}

// Parse returns the components in file, as [Format] writes it.
func Parse(file string) ([]Component, error) {
	// The list, then the heading and the text of each component.
	parts := strings.Split(file, separator)
	if len(parts)%2 == 0 {
		return nil, fmt.Errorf("unexpected number of separators: %d", len(parts)-1)
	}
	all := make([]Component, 0, len(parts)/2)
	for i := 1; i < len(parts); i += 2 {
		name, fields, _ := strings.Cut(parts[i], "\n")
		c := Component{Name: name, Text: strings.Trim(parts[i+1], "\n")}
		for line := range strings.Lines(fields) {
			key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ": ")
			switch key {
			case "Version":
				c.Version = value
			case "Type":
				c.Type = Type(value)
			case "License":
				c.License = value
			default:
				return nil, fmt.Errorf("%s: unexpected line %q", name, line)
			}
		}
		all = append(all, c)
	}
	return all, nil
}
