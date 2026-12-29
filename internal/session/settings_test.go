package session

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zorak1103/rootcanal/internal/config"
)

// TestManager_Send_CommandEndings runs commands whose ending used to swallow
// or break the exit marker against real shells. Each case is followed by a
// second command to prove the session is still usable.
func TestManager_Send_CommandEndings(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantOut  string
		wantCode int
	}{
		{"plain", "echo hi\n", "hi", 0},
		{"semicolon", "echo hi;\n", "hi", 0},
		{"background", "echo hi; sleep 1 &\n", "hi", 0},
		{"comment", "echo hi # note\n", "hi", 0},
		{"here-document", "cat <<EOF\nhi\nEOF\n", "hi", 0},
		{"quoted here-document", "cat <<'EOF'\nit's $HOME\nEOF\n", "it's $HOME", 0},
		{"single quotes", "echo 'a  b' \"it's\"\n", "a  b it's", 0},
		{"backslashes", "printf '%s' 'a\\b'\n", "a\\b", 0},
		{"multiple lines", "echo a\necho b\n", "a\nb", 0},
		{"blank", "  \n", "", 0},
		{"exit code with semicolon", "(exit 3);\n", "", 3},
		{"exit code with comment", "(exit 4) # note\n", "", 4},
	}
	for _, shell := range []string{"bash", "dash"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skipf("%s not in PATH", shell)
			}
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					m := newLiveExecManagerWithOptions(t, execServerOptions{shell: shell})
					id, err := m.Open(context.Background(), "h", "")
					if err != nil {
						t.Fatalf("Open: %v", err)
					}
					res, err := m.Send(context.Background(), id, SendInput{Input: tc.input, TimeoutMs: 5000})
					if err != nil {
						t.Fatalf("Send: %v", err)
					}
					if res.ExitCode == nil {
						t.Fatalf("no exit code: %+v", res)
					}
					if *res.ExitCode != tc.wantCode {
						t.Errorf("ExitCode = %d, want %d", *res.ExitCode, tc.wantCode)
					}
					if got := strings.TrimSpace(res.Output); got != tc.wantOut {
						t.Errorf("Output = %q, want %q", got, tc.wantOut)
					}

					next, err := m.Send(context.Background(), id, SendInput{Input: "echo next\n", TimeoutMs: 5000})
					if err != nil {
						t.Fatalf("follow-up Send: %v", err)
					}
					if next.ExitCode == nil || !strings.Contains(next.Output, "next") {
						t.Errorf("session unusable after command: %+v", next)
					}
				})
			}
		})
	}
}

// TestManager_Send_KeepsShellState guards against running the command in a
// subshell, which would lose cd/export between calls.
func TestManager_Send_KeepsShellState(t *testing.T) {
	requireSh(t)
	m := newLiveExecManager(t)
	id, err := m.Open(context.Background(), "h", "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := m.Send(context.Background(), id, SendInput{Input: "RC_VAR=kept;\n", TimeoutMs: 5000}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	res, err := m.Send(context.Background(), id, SendInput{Input: "echo $RC_VAR\n", TimeoutMs: 5000})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got := strings.TrimSpace(res.Output); got != "kept" {
		t.Errorf("Output = %q, want %q", got, "kept")
	}
}

// setHost replaces the settings of minCfg's host "h".
func setHost(cfg *config.Config, change func(*config.Host)) {
	h := cfg.Hosts["h"]
	change(&h)
	cfg.Hosts["h"] = h
}

func TestManager_Open_Term(t *testing.T) {
	tests := []struct {
		name, defaultTerm, hostTerm, want string
	}{
		{"global default", "dumb", "", "dumb"},
		{"custom global default", "vt100", "", "vt100"},
		{"host override", "dumb", "xterm-256color", "xterm-256color"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := minCfg()
			cfg.Limits.DefaultTerm = tc.defaultTerm
			setHost(cfg, func(h *config.Host) { h.Term = tc.hostTerm })
			fs := newFakeSession()
			m := newManager(cfg, fakeSessions(fs), nil)
			defer m.Shutdown(context.Background())
			if _, err := m.Open(context.Background(), "h", ""); err != nil {
				t.Fatalf("Open: %v", err)
			}
			if fs.ptyTerm != tc.want {
				t.Errorf("PTY term = %q, want %q", fs.ptyTerm, tc.want)
			}
		})
	}
}

func TestManager_CleanOutput(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name          string
		global, host  *bool
		wantEscapeSeq bool
	}{
		{"unset cleans", nil, nil, false},
		{"global true", &yes, nil, false},
		{"global false", &no, nil, true},
		{"host false overrides global true", &yes, &no, true},
		{"host true overrides global false", &no, &yes, false},
	}
	const colored = "\x1b[31mred\x1b[0m"
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := minCfg()
			cfg.Limits.DefaultCleanOutput = tc.global
			setHost(cfg, func(h *config.Host) { h.CleanOutput = tc.host })
			fs := newFakeSession()
			m := newManager(cfg, fakeSessions(fs), nil)
			defer m.Shutdown(context.Background())
			id, err := m.Open(context.Background(), "h", "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}

			want := "red"
			if tc.wantEscapeSeq {
				want = colored
			}
			for _, in := range []SendInput{
				{Input: "ls\n", TimeoutMs: 2000},
				{WaitIdleMs: 20},
			} {
				_, _ = fs.outWriter.Write([]byte(colored))
				res, err := m.Send(context.Background(), id, in)
				if err != nil {
					t.Fatalf("Send(%+v): %v", in, err)
				}
				if res.Output != want {
					t.Errorf("Send(%+v) output = %q, want %q", in, res.Output, want)
				}
			}
		})
	}
}

func TestManager_GC_HostIdleTimeout(t *testing.T) {
	tests := []struct {
		name                string
		global, host, sleep time.Duration
		wantOpen            bool
		wantReason          string
	}{
		// 11s also pins the GC tick rate: it must follow the shortest host timeout.
		{"shorter than default", time.Hour, 8 * time.Second, 11 * time.Second, false, "idle"},
		{"longer than default", time.Minute, time.Hour, 5 * time.Minute, true, ""},
		{"max age before long host timeout", time.Minute, 10 * time.Hour, 4*time.Hour + 2*time.Minute, false, "max_age"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := minCfg()
				cfg.Limits.DefaultIdleTimeout = tc.global
				setHost(cfg, func(h *config.Host) { h.IdleTimeout = tc.host })
				m := newManager(cfg, fakeSessions(newFakeSession()), nil)
				defer m.Shutdown(context.Background())
				id, err := m.Open(context.Background(), "h", "")
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				m.mu.RLock()
				s := m.sessions[id]
				m.mu.RUnlock()

				time.Sleep(tc.sleep)
				synctest.Wait()

				open := slices.ContainsFunc(m.List(), func(i SessionInfo) bool { return i.ID == id })
				if open != tc.wantOpen {
					t.Errorf("session open = %v, want %v", open, tc.wantOpen)
				}
				if got := s.closeReason(); got != tc.wantReason {
					t.Errorf("closedReason = %q, want %q", got, tc.wantReason)
				}
			})
		})
	}
}

func TestManager_Send_WaitIdleMs_Clamped(t *testing.T) {
	tests := []struct {
		name         string
		maxMs, reqMs int
		wantWait     time.Duration
		wantWarnings []string
	}{
		{"above cap", 200, 3000, 200 * time.Millisecond, []string{"wait_idle_ms clamped from 3000 to 200"}},
		{"at cap", 200, 200, 200 * time.Millisecond, nil},
		{"below cap", 200, 100, 100 * time.Millisecond, nil},
		{"no cap", 0, 3000, 3 * time.Second, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := minCfg()
				cfg.Limits.DefaultSendTimeoutMs = 100
				cfg.Limits.MaxSendTimeoutMs = tc.maxMs
				m := newManager(cfg, fakeSessions(newFakeSession()), nil)
				defer m.Shutdown(context.Background())
				id, err := m.Open(context.Background(), "h", "")
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				start := time.Now()
				res, err := m.Send(context.Background(), id, SendInput{WaitIdleMs: tc.reqMs})
				if err != nil {
					t.Fatalf("Send: %v", err)
				}
				if got := time.Since(start); got != tc.wantWait {
					t.Errorf("waited %v, want %v", got, tc.wantWait)
				}
				if !slices.Equal(res.Warnings, tc.wantWarnings) {
					t.Errorf("Warnings = %q, want %q", res.Warnings, tc.wantWarnings)
				}
			})
		})
	}
}
