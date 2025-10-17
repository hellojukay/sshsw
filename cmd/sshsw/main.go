package main

import (
    "errors"
    "flag"
    "fmt"
    "log"
    "os"
    "path/filepath"
    "strings"
    "golang.org/x/term"

    "sshsw/internal/store"
    "sshsw/internal/tui"
    "sshsw/internal/mux"
    ilog "sshsw/internal/log"
    "sshsw/internal/termutil"
)

var verbose bool

func debugf(format string, a ...any) {
    if verbose {
        fmt.Fprintf(os.Stderr, "[DEBUG] "+format+"\n", a...)
    }
}

func main() {
    // Parse root flags first to support global -v
    root := flag.NewFlagSet("sshsw", flag.ContinueOnError)
    root.BoolVar(&verbose, "v", false, "enable verbose diagnostics output")
    _ = root.Parse(os.Args[1:])

    // Enable internal debug logging for other packages
    ilog.Enabled = verbose

    // Capture terminal size at startup for consistent PTY sizing
    termutil.InitSize()

    // Only support global -v, no subcommands
    if root.NArg() > 0 {
        fmt.Println("Usage: sshsw [-v]")
        os.Exit(1)
    }

    debugf("Starting interactive UI")
    runInteractive()
}

func runInteractive() {
    dbPath := defaultDBPath()
    ensureDataDir()
    s := mustOpen(dbPath)
    defer s.Close()
    mgr := mux.NewManager()
    initialized, err := s.IsInitialized()
    if err != nil {
        log.Fatalf("failed to check initialization status: %v", err)
    }
    if !initialized {
        fmt.Println("First run detected, initializing database...")
        pwd := mustPromptPassword("Enter master password: ")
        confirm := mustPromptPassword("Confirm master password: ")
        if confirm != pwd {
            log.Fatalf("passwords do not match")
        }
        if err := s.Init(pwd); err != nil {
            log.Fatalf("initialization failed: %v", err)
        }
        if err := s.Unlock(pwd); err != nil {
            log.Fatalf("unlock failed: %v", err)
        }
        fmt.Println("Initialization completed")
    } else {
        pwd := mustPromptPassword("Enter master password to unlock: ")
        mustUnlock(s, pwd)
    }

    // Loop the menu; after actions, return to main screen until exit
    for {
        // Disable colors during TUI to avoid OSC sequences interference in some terminals
        prevNoColor := os.Getenv("NO_COLOR")
        os.Setenv("NO_COLOR", "1")
        res, err := tui.Run(s, mgr.ListActive)
        // Restore environment
        if prevNoColor == "" {
            os.Unsetenv("NO_COLOR")
        } else {
            os.Setenv("NO_COLOR", prevNoColor)
        }
        if err != nil {
            log.Fatalf("interactive UI error: %v", err)
        }
        debugf("TUI result: action=%s alias=%s", res.Action, res.Alias)
        switch res.Action {
        case tui.ActionAdd:
            if err := s.PutSession(res.NewSession.Alias, res.NewSession); err != nil {
                log.Fatalf("failed to save session: %v", err)
            }
            fmt.Println("Saved successfully")
            // Return to main screen and continue loop
        case tui.ActionEdit:
            // Update session based on interaction; support renaming when alias changes
            original := strings.TrimSpace(res.Alias)
            updated := res.NewSession
            if strings.TrimSpace(updated.Alias) == "" {
                updated.Alias = original
            }
            if err := s.PutSession(updated.Alias, updated); err != nil {
                log.Fatalf("failed to modify session: %v", err)
            }
            if updated.Alias != original {
                // For rename: remove old alias record
                _ = s.DeleteSession(original)
            }
            fmt.Println("Modified successfully")
        case tui.ActionConnect:
            sess, err := s.GetSession(res.Alias)
            if err != nil {
                log.Fatalf("failed to read session: %v", err)
            }
            // Always start a new background session; no reuse
            created, err := mgr.StartNew(sess)
            if err != nil {
                log.Fatalf("failed to start session: %v", err)
            }
            debugf("Started new session: id=%s alias=%s", created.ID, created.Alias)
            // Attach to the newly created session ID
            debugf("Attaching to session: id=%s", created.ID)
            if err := mgr.Attach(created.ID); err != nil {
                if !errors.Is(err, mux.ErrDetached) {
                    log.Fatalf("failed to attach: %v", err)
                }
                debugf("Detached from session: id=%s", created.ID)
            }
            // After detach, return to main screen
        case tui.ActionAttach:
            // Active list selection passes concrete session ID
            debugf("Attaching to existing session: id=%s", res.Alias)
            if err := mgr.Attach(res.Alias); err != nil {
                if !errors.Is(err, mux.ErrDetached) {
                    log.Fatalf("failed to attach: %v", err)
                }
                debugf("Detached from session: id=%s", res.Alias)
            }
        case tui.ActionDelete:
            if err := s.DeleteSession(res.Alias); err != nil {
                log.Fatalf("failed to delete session: %v", err)
            }
            fmt.Println("Deleted successfully")
        case tui.ActionExit:
            debugf("Stopping all sessions and exiting")
            mgr.StopAll()
            return
        case tui.ActionNone:
            return
        }
    }
}

// No subcommands; interactive UI only. Usage is: sshsw [-v]

func defaultDBPath() string {
    home, err := os.UserHomeDir()
    if err != nil {
        log.Fatalf("failed to get user home: %v", err)
    }
    return filepath.Join(home, ".sshsw", "sshsw.db")
}

func ensureDataDir() {
    home, _ := os.UserHomeDir()
    dir := filepath.Join(home, ".sshsw")
    _ = os.MkdirAll(dir, 0700)
}

func mustOpen(dbPath string) *store.Store {
    s, err := store.Open(dbPath)
    if err != nil {
        log.Fatalf("failed to open database: %v", err)
    }
    debugf("Database opened at %s", dbPath)
    return s
}

func mustUnlock(s *store.Store, pwd string) {
    if err := s.Unlock(pwd); err != nil {
        log.Fatalf("unlock failed: %v", err)
    }
    debugf("Database unlocked")
}

func mustPromptPassword(prompt string) string {
    fmt.Print(prompt)
    b, err := term.ReadPassword(int(os.Stdin.Fd()))
    fmt.Print("\n")
    if err != nil {
        log.Fatalf("failed to read password: %v", err)
    }
    return string(b)
}