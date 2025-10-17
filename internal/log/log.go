package log

import (
    "fmt"
    "os"
)

// Enabled controls whether debug logs are printed.
var Enabled bool

// Debugf prints formatted debug logs to stderr when Enabled is true.
func Debugf(format string, a ...any) {
    if Enabled {
        fmt.Fprintf(os.Stderr, "[DEBUG] "+format+"\n", a...)
    }
}