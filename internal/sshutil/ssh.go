package sshutil

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
	terminal "golang.org/x/crypto/ssh/terminal"

	ilog "sshsw/internal/log"
	"sshsw/internal/store"
	"sshsw/internal/termutil"
)

// NativeConn 封装原生 SSH 客户端与会话的基本流
type NativeConn struct {
	Client  *ssh.Client
	Session *ssh.Session
	Stdin   io.WriteCloser
	Stdout  io.Reader
	Stderr  io.Reader
}

// buildClientConfig 根据会话构建 ssh.ClientConfig
func buildClientConfig(sess store.Session) (*ssh.ClientConfig, error) {
	user := sess.User
	if user == "" {
		// 回退到当前系统用户
		user = os.Getenv("USER")
		if user == "" {
			return nil, errors.New("未指定用户名且无法获取系统用户")
		}
	}
	var auths []ssh.AuthMethod
	if sess.Password != "" {
		auths = append(auths, ssh.Password(sess.Password))
	}
	if sess.IdentityFile != "" {
		// 尝试加载私钥（不支持加密私钥的口令输入，后续可扩展）
		keyPath := sess.IdentityFile
		if !filepath.IsAbs(keyPath) {
			if home, _ := os.UserHomeDir(); home != "" {
				keyPath = filepath.Join(home, keyPath)
			}
		}
		if b, err := os.ReadFile(keyPath); err == nil {
			if signer, e := ssh.ParsePrivateKey(b); e == nil {
				auths = append(auths, ssh.PublicKeys(signer))
			}
		}
	}
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            auths,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // 后续可切换为 known_hosts 校验
	}
	return cfg, nil
}

// StartNativeSession 建立原生 SSH 客户端与交互式 Shell 会话（带 PTY）
func StartNativeSession(sess store.Session) (*NativeConn, error) {
	cfg, err := buildClientConfig(sess)
	if err != nil {
		return nil, err
	}
	host := sess.Host
	port := sess.Port
	if port == 0 {
		port = 22
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)), cfg)
	if err != nil {
		return nil, err
	}
	s, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	// 使用程序启动时捕获的终端大小，避免每次链接都重新获取
	w, h := termutil.InitialSize()
	ilog.Debugf("initial terminal size (cached): width=%d height=%d", w, h)
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	termName := os.Getenv("TERM")
	if termName == "" {
		termName = "xterm-256color"
	}
	ilog.Debugf("RequestPty(term=%s, h=%d, w=%d)", termName, h, w)
	// Try to set COLUMNS/LINES env to help shells that rely on env vars
	// Some servers may deny env requests; ignore errors.
	_ = s.Setenv("COLUMNS", strconv.Itoa(w))
	_ = s.Setenv("LINES", strconv.Itoa(h))
	if err := s.RequestPty(termName, h, w, modes); err != nil {
		_ = s.Close()
		_ = client.Close()
		return nil, err
	}

	stdin, err := s.StdinPipe()
	if err != nil {
		_ = s.Close()
		_ = client.Close()
		return nil, err
	}
	stdout, err := s.StdoutPipe()
	if err != nil {
		_ = s.Close()
		_ = client.Close()
		return nil, err
	}
	stderr, err := s.StderrPipe()
	if err != nil {
		_ = s.Close()
		_ = client.Close()
		return nil, err
	}
	if err := s.Shell(); err != nil {
		_ = s.Close()
		_ = client.Close()
		return nil, err
	}
	// Ensure remote PTY has correct size after shell starts
	_ = s.WindowChange(h, w)
	ilog.Debugf("Post-shell WindowChange h=%d w=%d", h, w)
	// Some servers apply size after shell init; send a delayed frame to stabilize
	go func(h2, w2 int) {
		time.Sleep(150 * time.Millisecond)
		_ = s.WindowChange(h2, w2)
		ilog.Debugf("Delayed WindowChange h=%d w=%d", h2, w2)
	}(h, w)
	return &NativeConn{Client: client, Session: s, Stdin: stdin, Stdout: stdout, Stderr: stderr}, nil
}

// RunDirectSSH 使用原生 SSH 会话在当前终端直接连接（不进入后台管理器）
func RunDirectSSH(sess store.Session) error {
	conn, err := StartNativeSession(sess)
	if err != nil {
		return err
	}
	defer conn.Session.Close()
	defer conn.Client.Close()

	// 设置终端原始模式
	fd := int(os.Stdin.Fd())
	oldState, err := terminal.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer terminal.Restore(fd, oldState)

	// 调整窗口大小变化
	go func() {
		// 简化：每 1 秒检查一次大小变化
		var ow, oh = 0, 0
		for {
			w, h, e := terminal.GetSize(int(os.Stdout.Fd()))
			if e != nil {
				ilog.Debugf("window size poll failed: %v", e)
				time.Sleep(time.Second)
				continue
			}
			if w != ow || h != oh {
				_ = conn.Session.WindowChange(h, w)
				ilog.Debugf("WindowChange to h=%d w=%d", h, w)
				ow, oh = w, h
			}
			time.Sleep(time.Second)
		}
	}()

	// 输出复制
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(os.Stdout, conn.Stdout)
		close(done)
	}()
	go func() {
		_, _ = io.Copy(os.Stderr, conn.Stderr)
	}()

	// 输入复制
	go func() {
		_, _ = io.Copy(conn.Stdin, os.Stdin)
	}()

	// keepalive
	go func() {
		for {
			time.Sleep(10 * time.Second)
			_, _, _ = conn.Client.SendRequest("keepalive@openssh.com", false, nil)
		}
	}()

	<-done
	return nil
}