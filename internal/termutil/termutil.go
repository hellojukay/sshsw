package termutil

import (
    "os"

    terminal "golang.org/x/crypto/ssh/terminal"
    ilog "sshsw/internal/log"
)

var initialW, initialH int
var initialized bool

// GetSize returns the terminal width and height.
// It tries stdout first (better on Windows), then falls back to stdin.
// Logs both attempts for diagnostics.
func GetSize() (int, int) {
    // Try stdout
    w, h, err := terminal.GetSize(int(os.Stdout.Fd()))
    if err == nil && w > 0 && h > 0 {
        ilog.Debugf("termutil: stdout size w=%d h=%d", w, h)
        return w, h
    }
    if err != nil {
        ilog.Debugf("termutil: stdout GetSize failed: %v", err)
    } else {
        ilog.Debugf("termutil: stdout size invalid w=%d h=%d", w, h)
    }

    // Fallback to stdin
    w2, h2, err2 := terminal.GetSize(int(os.Stdin.Fd()))
    if err2 == nil && w2 > 0 && h2 > 0 {
        ilog.Debugf("termutil: stdin size w=%d h=%d", w2, h2)
        return w2, h2
    }

    // Final fallback
    ilog.Debugf("termutil: stdin GetSize failed: %v; fallback 120x30", err2)
    return 120, 30
}

// InitSize captures the terminal size at program startup.
// Safe to call multiple times; only the first successful capture persists.
func InitSize() {
    if initialized {
        return
    }
    w, h := GetSize()
    initialW, initialH = w, h
    initialized = true
    ilog.Debugf("termutil: initialized size w=%d h=%d", w, h)
}

// InitialSize returns the size captured at startup.
// If not initialized, it will capture now and return that value.
func InitialSize() (int, int) {
    if !initialized {
        InitSize()
    }
    return initialW, initialH
}