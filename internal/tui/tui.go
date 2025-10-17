package tui

import (
    "fmt"
    "strings"

    tea "github.com/charmbracelet/bubbletea"
    "github.com/charmbracelet/bubbles/textinput"

    "sshsw/internal/store"
)

type Action string

const (
    ActionNone    Action = "none"
    ActionAdd     Action = "add"
    ActionConnect Action = "connect"
    ActionAttach  Action = "attach"
    ActionEdit    Action = "edit"
    ActionDelete  Action = "delete"
    ActionExit    Action = "exit"
)

type Result struct {
    Action      Action
    Alias       string
    NewSession  store.Session
}

type screen string

const (
    screenMenu          screen = "menu"
    screenSelectSaved   screen = "select_saved"
    screenAddForm       screen = "add_form"
    screenActiveSession screen = "active_sessions"
    screenSelectSavedEdit   screen = "select_saved_edit"
    screenSelectSavedDelete screen = "select_saved_delete"
    screenEditForm          screen = "edit_form"
)

type model struct {
    s             *store.Store
    scr           screen
    menuOptions   []string
    selectedIndex int

    savedAliases   []string
    activeAliases  []string

    ti       textinput.Model
    addStage int
    sess     store.Session

    listActive func() []string
    result Result
}

func initialModel(s *store.Store, listActive func() []string) model {
    m := model{s: s, listActive: listActive}
    m.scr = screenMenu
    m.menuOptions = []string{"Add Server", "Connect Saved Server", "Select Active Session", "Edit Saved Server", "Delete Saved Server", "Exit"}
    m.ti = textinput.New()
    m.ti.Prompt = ""
    return m
}

func (m model) Init() tea.Cmd {
    // Force an initial message to trigger immediate render, so returning
    // from an SSH session does not require an extra Enter to see the menu.
    return textinput.Blink
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
    switch msg := msg.(type) {
    case tea.KeyMsg:
        switch msg.String() {
        case "ctrl+c":
            m.result.Action = ActionExit
            return m, tea.Quit
        case "esc":
            if m.scr != screenMenu {
                m.scr = screenMenu
                m.selectedIndex = 0
                return m, nil
            }
        case "up":
            if m.selectedIndex > 0 {
                m.selectedIndex--
            }
            return m, nil
        case "k":
            // Vim-style up
            if m.scr == screenAddForm {
                break
            }
            if m.selectedIndex > 0 {
                m.selectedIndex--
            }
            return m, nil
        case "down":
            switch m.scr {
            case screenMenu:
                if m.selectedIndex < len(m.menuOptions)-1 {
                    m.selectedIndex++
                }
            case screenSelectSaved:
                if m.selectedIndex < len(m.savedAliases)-1 {
                    m.selectedIndex++
                }
            case screenActiveSession:
                if m.selectedIndex < len(m.activeAliases)-1 {
                    m.selectedIndex++
                }
            case screenSelectSavedEdit:
                if m.selectedIndex < len(m.savedAliases)-1 {
                    m.selectedIndex++
                }
            case screenSelectSavedDelete:
                if m.selectedIndex < len(m.savedAliases)-1 {
                    m.selectedIndex++
                }
            }
            return m, nil
        case "j":
            // Vim-style down
            if m.scr == screenAddForm {
                break
            }
            switch m.scr {
            case screenMenu:
                if m.selectedIndex < len(m.menuOptions)-1 {
                    m.selectedIndex++
                }
            case screenSelectSaved:
                if m.selectedIndex < len(m.savedAliases)-1 {
                    m.selectedIndex++
                }
            case screenActiveSession:
                if m.selectedIndex < len(m.activeAliases)-1 {
                    m.selectedIndex++
                }
            case screenSelectSavedEdit:
                if m.selectedIndex < len(m.savedAliases)-1 {
                    m.selectedIndex++
                }
            case screenSelectSavedDelete:
                if m.selectedIndex < len(m.savedAliases)-1 {
                    m.selectedIndex++
                }
            }
            return m, nil
        case "enter":
            switch m.scr {
            case screenMenu:
                switch m.selectedIndex {
                case 0: // add
                    m.scr = screenAddForm
                    m.addStage = 0
                    m.ti.Reset()
                    m.ti.Placeholder = "Alias"
                    m.ti.Focus()
                case 1: // connect saved
                    aliases, _ := m.s.ListAliases()
                    m.savedAliases = aliases
                    m.selectedIndex = 0
                    m.scr = screenSelectSaved
                case 2: // active sessions
                    if m.listActive != nil {
                        m.activeAliases = m.listActive()
                    } else {
                        m.activeAliases = nil
                    }
                    m.selectedIndex = 0
                    m.scr = screenActiveSession
                case 3: // edit saved
                    aliases, _ := m.s.ListAliases()
                    m.savedAliases = aliases
                    m.selectedIndex = 0
                    m.scr = screenSelectSavedEdit
                case 4: // delete saved
                    aliases, _ := m.s.ListAliases()
                    m.savedAliases = aliases
                    m.selectedIndex = 0
                    m.scr = screenSelectSavedDelete
                case 5: // exit
                    m.result.Action = ActionExit
                    return m, tea.Quit
                }
            case screenSelectSaved:
                if len(m.savedAliases) > 0 {
                    m.result.Action = ActionConnect
                    m.result.Alias = m.savedAliases[m.selectedIndex]
                    return m, tea.Quit
                }
            case screenActiveSession:
                if len(m.activeAliases) > 0 {
                    m.result.Action = ActionAttach
                    m.result.Alias = m.activeAliases[m.selectedIndex]
                    return m, tea.Quit
                }
            case screenSelectSavedEdit:
                if len(m.savedAliases) > 0 {
                    // 载入原会话作为初始值
                    alias := m.savedAliases[m.selectedIndex]
                    sess, err := m.s.GetSession(alias)
                    if err != nil {
                        // 读取失败则返回主菜单
                        m.scr = screenMenu
                        m.selectedIndex = 0
                        break
                    }
                    m.sess = sess
                    m.result.Alias = alias // 原别名，用于主程序处理重命名
                    m.addStage = 0
                    m.ti.Reset()
                    m.ti.Placeholder = m.sess.Alias
                    m.ti.Focus()
                    m.scr = screenEditForm
                }
            case screenSelectSavedDelete:
                if len(m.savedAliases) > 0 {
                    m.result.Action = ActionDelete
                    m.result.Alias = m.savedAliases[m.selectedIndex]
                    return m, tea.Quit
                }
            case screenAddForm, screenEditForm:
                val := strings.TrimSpace(m.ti.Value())
                switch m.addStage {
                case 0:
                    if m.scr == screenEditForm {
                        if val == "" {
                            // 保留原值
                        } else {
                            m.sess.Alias = val
                        }
                    } else {
                        m.sess.Alias = val
                    }
                    m.addStage = 1
                    m.ti.Reset()
                    if m.scr == screenEditForm {
                        m.ti.Placeholder = m.sess.Host
                    } else {
                        m.ti.Placeholder = "Host (example.com or 192.168.1.10)"
                    }
                case 1:
                    if m.scr == screenEditForm {
                        if val == "" {
                            // Keep original value
                        } else {
                            m.sess.Host = val
                        }
                    } else {
                        m.sess.Host = val
                    }
                    m.addStage = 2
                    m.ti.Reset()
                    if m.scr == screenEditForm {
                        m.ti.Placeholder = m.sess.User
                    } else {
                        m.ti.Placeholder = "Username"
                    }
                case 2:
                    if m.scr == screenEditForm {
                        if val == "" {
                            // Keep original value
                        } else {
                            m.sess.User = val
                        }
                    } else {
                        m.sess.User = val
                    }
                    m.addStage = 3
                    m.ti.Reset()
                    if m.scr == screenEditForm {
                        m.ti.Placeholder = fmt.Sprintf("%d", m.sess.Port)
                    } else {
                        m.ti.Placeholder = "Port (default 22)"
                    }
                case 3:
                    if m.scr == screenEditForm {
                        if val != "" {
                            var p int
                            fmt.Sscanf(val, "%d", &p)
                            if p > 0 {
                                m.sess.Port = p
                            }
                        }
                    } else {
                        m.sess.Port = 22
                        if val != "" {
                            var p int
                            fmt.Sscanf(val, "%d", &p)
                            if p > 0 {
                                m.sess.Port = p
                            }
                        }
                    }
                    m.addStage = 4
                    m.ti.Reset()
                    if m.scr == screenEditForm {
                        m.ti.Placeholder = m.sess.IdentityFile
                    } else {
                        m.ti.Placeholder = "Identity file path (optional)"
                    }
                case 4:
                    if m.scr == screenEditForm {
                        if val == "" {
                            // Keep original value
                        } else if val == "-" {
                            m.sess.IdentityFile = ""
                        } else {
                            m.sess.IdentityFile = val
                        }
                    } else {
                        m.sess.IdentityFile = val
                    }
                    m.addStage = 5
                    m.ti.Reset()
                    m.ti.Placeholder = "SSH password (optional)"
                    m.ti.EchoMode = textinput.EchoNone
                case 5:
                    if m.scr == screenEditForm {
                        if val == "" {
                            // Keep original value
                        } else if val == "-" {
                            m.sess.Password = ""
                        } else {
                            m.sess.Password = val
                        }
                        m.result.Action = ActionEdit
                        m.result.NewSession = m.sess
                        return m, tea.Quit
                    } else {
                        m.sess.Password = val
                        m.result.Action = ActionAdd
                        m.result.NewSession = m.sess
                        return m, tea.Quit
                    }
                }
            }
        }
    }
    if m.scr == screenAddForm {
        var cmd tea.Cmd
        m.ti, cmd = m.ti.Update(msg)
        return m, cmd
    }
    if m.scr == screenEditForm {
        var cmd tea.Cmd
        m.ti, cmd = m.ti.Update(msg)
        return m, cmd
    }
    return m, nil
}

func (m model) View() string {
    switch m.scr {
    case screenMenu:
        return renderMenu("Please select an action", m.menuOptions, m.selectedIndex)
    case screenSelectSaved:
        if len(m.savedAliases) == 0 {
            return "No saved sessions. Press ESC to return."
        }
        return renderMenu("Select a saved session to connect", m.savedAliases, m.selectedIndex)
    case screenSelectSavedEdit:
        if len(m.savedAliases) == 0 {
            return "No saved sessions. Press ESC to return."
        }
        return renderMenu("Select a saved session to edit", m.savedAliases, m.selectedIndex)
    case screenSelectSavedDelete:
        if len(m.savedAliases) == 0 {
            return "No saved sessions. Press ESC to return."
        }
        return renderMenu("Select a saved session to delete", m.savedAliases, m.selectedIndex)
    case screenActiveSession:
        if len(m.activeAliases) == 0 {
            return "No active sessions. Press ESC to return."
        }
        return renderMenu("Select an active session to attach", m.activeAliases, m.selectedIndex)
    case screenAddForm:
        label := []string{"Alias", "Host", "Username", "Port", "Identity file", "SSH password"}[m.addStage]
        return fmt.Sprintf("Add Server - %s\n\n%s\n", label, m.ti.View())
    case screenEditForm:
        label := []string{"Alias (blank to keep)", "Host (blank to keep)", "Username (blank to keep)", "Port (blank to keep)", "Identity file (blank to keep, '-' to clear)", "SSH password (blank to keep, '-' to clear)"}[m.addStage]
        return fmt.Sprintf("Edit Server - %s\n\n%s\n", label, m.ti.View())
    default:
        return ""
    }
}

func renderMenu(title string, items []string, selected int) string {
    var b strings.Builder
    b.WriteString(title + "\n\n")
    for i, it := range items {
        if i == selected {
            b.WriteString("> " + it + "\n")
        } else {
            b.WriteString("  " + it + "\n")
        }
    }
    b.WriteString("\nUse Up/Down or j/k to select, Enter to confirm, ESC to go back, Ctrl+C to quit")
    return b.String()
}

// Run starts the TUI and returns the user's selected action
func Run(s *store.Store, listActive func() []string) (Result, error) {
    m := initialModel(s, listActive)
    // Use AltScreen to isolate TUI rendering and avoid escape sequence pollution
    p := tea.NewProgram(m, tea.WithAltScreen())
    finalModel, err := p.StartReturningModel()
    if err != nil {
        return Result{}, err
    }
    res := finalModel.(model).result
    return res, nil
}