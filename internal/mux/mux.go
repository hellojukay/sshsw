package mux

import (
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "sync"
    "time"

    "golang.org/x/sys/unix"
    terminal "golang.org/x/crypto/ssh/terminal"
    "os/signal"
    "syscall"

    "sshsw/internal/sshutil"
    "sshsw/internal/store"
    ilog "sshsw/internal/log"
    "sshsw/internal/termutil"
)

var ErrDetached = errors.New("detached")

type Manager struct {
    mu       sync.Mutex
    sessions map[string]*Session // key: sessionID (e.g., alias#1)
    counters map[string]int      // alias -> next counter
}

type Session struct {
    Alias    string
    ID       string
    Cmd      *exec.Cmd
    Pty      *os.File
    closed   chan struct{}
    doneOnce sync.Once
    bufMu    sync.Mutex
    buf      []byte
    bufMax   int
    password string
    injectedPass bool
    acceptedHostKey bool
    Native   *sshutil.NativeConn
}

// appendBuffer appends output to the session ring buffer, trimming oldest data
// to maintain a maximum size. It is safe for concurrent use.
func (s *Session) appendBuffer(b []byte) {
    if len(b) == 0 || s.bufMax <= 0 {
        return
    }
    s.bufMu.Lock()
    defer s.bufMu.Unlock()

    if len(s.buf)+len(b) <= s.bufMax {
        s.buf = append(s.buf, b...)
        return
    }
    // Need to drop oldest bytes to fit new data
    over := len(s.buf) + len(b) - s.bufMax
    if over >= len(s.buf) {
        // New data itself may exceed capacity; keep last tail of b
        if len(b) > s.bufMax {
            s.buf = append(s.buf[:0], b[len(b)-s.bufMax:]...)
        } else {
            s.buf = append(s.buf[:0], b...)
        }
        return
    }
    s.buf = append(s.buf[over:], b...)
}

// snapshotBuffer returns a copy of the current buffer content.
func (s *Session) snapshotBuffer() []byte {
    s.bufMu.Lock()
    defer s.bufMu.Unlock()
    if len(s.buf) == 0 {
        return nil
    }
    out := make([]byte, len(s.buf))
    copy(out, s.buf)
    return out
}

func NewManager() *Manager {
    return &Manager{sessions: make(map[string]*Session), counters: make(map[string]int)}
}

// StartNew 启动一个新的后台 SSH 会话（不复用）
func (m *Manager) StartNew(sess store.Session) (*Session, error) {
    // 生成新的会话 ID：alias#<n>
    m.mu.Lock()
    n := m.counters[sess.Alias] + 1
    m.counters[sess.Alias] = n
    id := fmt.Sprintf("%s#%d", sess.Alias, n)
    m.mu.Unlock()

    // 使用原生 SSH 客户端启动后台会话
    nconn, err := sshutil.StartNativeSession(sess)
    if err != nil {
        return nil, err
    }
    s := &Session{Alias: sess.Alias, ID: id, Native: nconn, closed: make(chan struct{})}
    // Keep a ring buffer of recent output to restore view on reattach
    s.bufMax = 1024 * 1024 // 1MB
    s.buf = make([]byte, 0, s.bufMax)
    s.password = sess.Password

    // 注册到管理器
    m.mu.Lock()
    m.sessions[id] = s
    m.mu.Unlock()

    // 后台等待会话结束并清理
    go func() {
        _ = nconn.Session.Wait()
        s.doneOnce.Do(func() { close(s.closed) })
        _ = nconn.Session.Close()
        _ = nconn.Client.Close()
        m.mu.Lock()
        delete(m.sessions, id)
        m.mu.Unlock()
    }()

    return s, nil
}

// ListActive returns current active session IDs (format alias#n)
func (m *Manager) ListActive() []string {
    m.mu.Lock()
    defer m.mu.Unlock()
    out := make([]string, 0, len(m.sessions))
    for id := range m.sessions {
        out = append(out, id)
    }
    return out
}

// Attach to a specific session by ID; press ESC + d to detach and return
func (m *Manager) Attach(id string) error {
    m.mu.Lock()
    s, ok := m.sessions[id]
    m.mu.Unlock()
    if !ok {
        return fmt.Errorf("session not found: %s", id)
    }

    // Enter alternate screen to present a clean, dedicated view
    // Clear screen and scrollback; restore on detach/exit
    io.WriteString(os.Stdout, "\x1b[?1049h\x1b[H\x1b[2J\x1b[3J")
    defer io.WriteString(os.Stdout, "\x1b[?1049l")

    // Switch terminal to raw mode
    fd := int(os.Stdin.Fd())
    oldState, err := terminal.MakeRaw(fd)
    if err != nil {
        return err
    }
    defer terminal.Restore(fd, oldState)
    // Make stdin non-blocking so we can promptly detect session close
    _ = unix.SetNonblock(fd, true)
    defer unix.SetNonblock(fd, false)

    // 初始窗口同步（原生 SSH）
    if s.Native != nil {
        w, h := termutil.GetSize()
        _ = s.Native.Session.WindowChange(h, w)
        ilog.Debugf("Attach initial WindowChange h=%d w=%d", h, w)
        // Send a delayed frame to strengthen propagation for some shells
        go func(h2, w2 int) {
            time.Sleep(150 * time.Millisecond)
            _ = s.Native.Session.WindowChange(h2, w2)
            ilog.Debugf("Attach delayed WindowChange h=%d w=%d", h2, w2)
        }(h, w)
    }
    // 监听窗口变化
    ch := make(chan os.Signal, 1)
    signal.Notify(ch, syscall.SIGWINCH)
    go func() {
        for range ch {
            w, h := termutil.GetSize()
            if s.Native != nil {
                _ = s.Native.Session.WindowChange(h, w)
                ilog.Debugf("Attach SIGWINCH WindowChange h=%d w=%d", h, w)
            }
        }
    }()

    // Do not write any text to the terminal on attach to avoid pollution

    detached := make(chan struct{})

    // Before starting streaming, print snapshot of previous output
    if snap := s.snapshotBuffer(); len(snap) > 0 {
        _, _ = os.Stdout.Write(snap)
    }

    // 输出循环（原生 SSH）：分别复制 stdout/stderr 到本地，并缓冲
    go func() {
        buf := make([]byte, 4096)
        for {
            select {
            case <-detached:
                return
            case <-s.closed:
                return
            default:
            }
            n, err := s.Native.Stdout.Read(buf)
            if n > 0 {
                _, _ = os.Stdout.Write(buf[:n])
                s.appendBuffer(buf[:n])
            }
            if err != nil {
                if err == io.EOF {
                    return
                }
                time.Sleep(10 * time.Millisecond)
            }
        }
    }()
    go func() {
        buf := make([]byte, 4096)
        for {
            select {
            case <-detached:
                return
            case <-s.closed:
                return
            default:
            }
            n, err := s.Native.Stderr.Read(buf)
            if n > 0 {
                _, _ = os.Stdout.Write(buf[:n])
                s.appendBuffer(buf[:n])
            }
            if err != nil {
                if err == io.EOF {
                    return
                }
                time.Sleep(10 * time.Millisecond)
            }
        }
    }()

    // Input loop (stdin -> pty), intercept ESC+d as detach
    var lastESC bool
    inbuf := make([]byte, 1024)
    for {
        select {
        case <-s.closed:
            return nil
        default:
        }
        n, err := os.Stdin.Read(inbuf)
        if err != nil {
            if err == io.EOF {
                // stdin 结束则视为断开
                close(detached)
                return ErrDetached
            }
            // Non-blocking read may have no data; short sleep to avoid busy loop
            time.Sleep(10 * time.Millisecond)
            continue
        }
        if n == 0 {
            continue
        }
        // 逐字节处理以检测 ESC+d
        out := make([]byte, 0, n)
        for i := 0; i < n; i++ {
            b := inbuf[i]
            if !lastESC {
                if b == 0x1B { // ESC
                    lastESC = true
                    continue
                }
                out = append(out, b)
            } else {
                // 上一个是 ESC
                if b == 'd' || b == 'D' {
                    // 触发断开
                    close(detached)
                    return ErrDetached
                }
                // Not 'd': pass ESC and current byte through
                out = append(out, 0x1B, b)
                lastESC = false
            }
        }
        if len(out) > 0 {
            if s.Native != nil {
                _, _ = s.Native.Stdin.Write(out)
            }
        }
    }
}

// Stop 停止并移除指定会话（按会话 ID）
func (m *Manager) Stop(id string) error {
    m.mu.Lock()
    s, ok := m.sessions[id]
    m.mu.Unlock()
    if !ok {
        return nil
    }
    // 原生模式：关闭会话与客户端
    if s.Native != nil {
        _ = s.Native.Session.Close()
        _ = s.Native.Client.Close()
        return nil
    }
    // 兼容旧模式：尝试终止进程
    if s.Pty != nil {
        _ = s.Pty.Close()
    }
    if s.Cmd != nil && s.Cmd.Process != nil {
        _ = s.Cmd.Process.Kill()
    }
    return nil
}

// StopAll 停止所有会话
func (m *Manager) StopAll() {
    m.mu.Lock()
    ids := make([]string, 0, len(m.sessions))
    for id := range m.sessions {
        ids = append(ids, id)
    }
    m.mu.Unlock()
    for _, id := range ids {
        _ = m.Stop(id)
    }
}

// Start 保留旧名，转发到 StartNew
func (m *Manager) Start(sess store.Session) (*Session, error) { return m.StartNew(sess) }