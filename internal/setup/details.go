package setup

import (
	"fmt"
	"regexp"
	"strings"
)

var setsVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// CheckDetails makes sure that Docker Compose reads a file with details just as
// the user wrote it. Compose drops what follows a "$" in a value without
// quotes, and repeats a line that it can't read. Such a line can hold a
// password, so an error here gives only its number.
// https://docs.docker.com/reference/compose-file/services/#env_file-format
func CheckDetails(text []byte) error {
	for i, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name := setsVariable.FindString(line)
		if name == "" {
			return fmt.Errorf("line %d doesn't look like NAME=value", i+1)
		}
		value := line[len(name):]
		single := len(value) > 1 && value[0] == '\'' && value[len(value)-1] == '\'' && !strings.ContainsAny(value[1:len(value)-1], `'\`)
		double := len(value) > 1 && value[0] == '"' && value[len(value)-1] == '"' && !strings.ContainsAny(value[1:len(value)-1], `"\$`)
		if !single && !double && strings.ContainsAny(value, `'"$#\`) {
			return fmt.Errorf("line %d has a value with a quote, $, # or \\ in it. Put the whole value in single quotes. Croft can't use a value that has a single quote or \\ itself", i+1)
		}
	}
	return nil
}
