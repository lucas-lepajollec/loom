package nativeagent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/store"
)

type submission struct {
	action Action
	reply  chan error
}

func workerArgs(s Session, nativeID string, interactive bool) []string {
	var args []string
	switch s.Provider {
	case "claude":
		if !interactive {
			args = []string{"-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages", "--permission-prompts", "host", "--permission-prompt-tool", "stdio"}
		}
		if s.mode != "" {
			args = append(args, "--permission-mode", s.mode)
		}
		if nativeID != "" {
			args = append(args, "--resume", nativeID)
		} else {
			args = append(args, "--session-id", s.ID)
		}
	case "codex":
		if !interactive {
			return []string{"app-server", "--stdio"}
		}
		if s.mode != "" {
			args = append(args, "-c", "approval_policy="+strconv.Quote(s.mode))
		}
		if s.Effort != "" {
			args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(s.Effort))
		}
		if nativeID != "" {
			args = append(args, "resume", nativeID)
		}
	case "antigravity":
		if !interactive {
			args = []string{"acp"}
		} else if nativeID != "" {
			args = append(args, "--conversation", nativeID)
		}
	default:
		return nil
	}
	if s.Model != "" && (s.Provider != "antigravity" || interactive) {
		args = append(args, "--model", s.Model)
	}
	if s.Effort != "" && (s.Provider == "claude" || (s.Provider == "antigravity" && interactive)) {
		args = append(args, "--effort", s.Effort)
	}
	return args
}

// Worker runs in the owned tmux pane. Only this process writes its journal and
// consumes CLI stdout. Restarting the HTTP server leaves both descriptors open.
func Worker(root, id string) error {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	s, e := Read(root, id)
	if e != nil {
		return e
	}
	dir := filepath.Join(root, id)
	journal, e := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer journal.Close()
	enc := json.NewEncoder(journal)
	var writeErr error
	var summary Summary
	emit := func(v Event) {
		if writeErr != nil {
			return
		}
		if v.Kind == "identity" {
			writeErr = store.WriteFileAtomic(filepath.Join(dir, "identity"), []byte(v.Text), 0600)
			if writeErr != nil {
				return
			}
		}
		writeErr = enc.Encode(v)
		if writeErr == nil {
			writeErr = summary.observe(dir, v)
		}
	}
	defer func() { emit(Event{Kind: "state", Key: "stopped"}) }()
	if want := audited[s.Provider]; want != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		bin, err := executable(profiles[s.Provider])
		if err != nil {
			cancel()
			return err
		}
		probe := exec.CommandContext(ctx, bin, "--version")
		probe.Env = privateEnv()
		probe.Dir = dir
		raw, err := probe.Output()
		cancel()
		version := strings.TrimSpace(string(raw))
		matched := false
		for _, word := range strings.Fields(version) {
			if strings.TrimPrefix(word, "v") == want {
				matched = true
				break
			}
		}
		if err != nil || !matched {
			emit(Event{Kind: "diagnostic", Text: s.Provider + " version differs from tested " + want + ". Run tools/check-agent-clis.py."})
		}
	}
	tmp, e := os.MkdirTemp("", "loom-agent-socket-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	socket := filepath.Join(tmp, "control")
	listener, e := net.Listen("unix", socket)
	if e != nil {
		return e
	}
	defer listener.Close()
	if e = store.WriteFileAtomic(filepath.Join(dir, "endpoint"), []byte(socket), 0600); e != nil {
		return e
	}
	defer os.Remove(filepath.Join(dir, "endpoint"))
	inbox := make(chan submission)
	done := make(chan struct{})
	defer close(done)
	server := &http.Server{ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/action" {
			http.NotFound(w, r)
			return
		}
		var a Action
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 100<<10)).Decode(&a) != nil || !validID.MatchString(a.ID) {
			http.Error(w, "invalid action", 400)
			return
		}
		sub := submission{a, make(chan error, 1)}
		select {
		case inbox <- sub:
		case <-done:
			http.Error(w, "session ended", 410)
			return
		case <-r.Context().Done():
			return
		}
		select {
		case e := <-sub.reply:
			if e != nil {
				http.Error(w, e.Error(), 409)
			} else {
				w.WriteHeader(204)
			}
		case <-r.Context().Done():
		}
	})}
	go server.Serve(listener)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	if e = os.MkdirAll(filepath.Join(dir, "receipts"), 0700); e != nil {
		return e
	}
	identity, _ := os.ReadFile(filepath.Join(dir, "identity"))
	nativeID := string(identity)
	interactive := !structured(s.Provider)
	// Successful action IDs are tracked by the pane owner across web restarts.
	seen := map[string][32]byte{}
	for {
		if writeErr != nil {
			return writeErr
		}
		next, updated, err := runChild(s, nativeID, interactive, inbox, emit, seen, filepath.Join(dir, "receipts"))
		if err != nil {
			emit(Event{Kind: "error", Text: err.Error()})
			if interactive || !structured(s.Provider) {
				return err
			}
			emit(Event{Kind: "state", Key: "failed"})
			// Broken protocol or unavailable account: keep the pane addressable so the
			// operator can open the installed CLI's login, diagnostics or resume UI.
			for {
				sub := <-inbox
				if sub.action.Kind == "terminal" || sub.action.Kind == "close" {
					next = sub.action.Kind
					sub.reply <- nil
					break
				}
				sub.reply <- errors.New("CLI protocol unavailable; open the terminal")
			}
		}
		if next == "close" {
			return nil
		}
		nativeID = updated
		interactive = next == "terminal"
	}
}

func runChild(s Session, nativeID string, interactive bool, inbox <-chan submission, emit func(Event), seen map[string][32]byte, receiptDir string) (next, identity string, err error) {
	dir := filepath.Dir(receiptDir)
	prefs, err := loadSettings(dir, s)
	if err != nil {
		return "", nativeID, err
	}
	s.Model, s.Effort, s.mode = prefs.Model, prefs.Effort, prefs.Mode
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bin, err := executable(profiles[s.Provider])
	if err != nil {
		return "", nativeID, err
	}
	cmd := exec.CommandContext(ctx, bin, workerArgs(s, nativeID, interactive)...)
	cmd.Dir = s.Dir
	cmd.Env = append(privateEnv(), "LOOM_SESSION_ID="+s.ID, "LOOM_HOME="+filepath.Dir(filepath.Dir(filepath.Dir(receiptDir))))
	cmd.Stderr = os.Stderr
	if s.Provider == "claude" {
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	}
	var input io.WriteCloser
	var output io.ReadCloser
	if interactive {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
	} else {
		ownProtocolProcess(cmd)
		if input, err = cmd.StdinPipe(); err != nil {
			return
		}
		defer input.Close()
		if output, err = cmd.StdoutPipe(); err != nil {
			return
		}
	}
	if err = cmd.Start(); err != nil {
		return
	}
	exited := make(chan error, 1)
	lines := make(chan frame, 8)
	if interactive {
		go func() { exited <- cmd.Wait() }()
	} else {
		go func() {
			scan := bufio.NewScanner(output)
			scan.Buffer(make([]byte, 65536), 4<<20)
			var readErr error
			for scan.Scan() {
				var m frame
				dec := json.NewDecoder(strings.NewReader(scan.Text()))
				dec.UseNumber()
				if err := dec.Decode(&m); err != nil || m == nil {
					readErr = errors.New("invalid CLI protocol frame")
					break
				}
				select {
				case lines <- m:
				case <-ctx.Done():
				}
			}
			if readErr == nil {
				readErr = scan.Err()
			}
			if readErr != nil {
				cancel()
			}
			close(lines)
			waitErr := cmd.Wait()
			if readErr != nil {
				waitErr = readErr
			}
			exited <- waitErr
		}()
	}
	defer func() {
		cancel()
		if input != nil {
			_ = input.Close()
		}
		if exited != nil {
			<-exited
		}
	}()
	p := newProtocol(s, emit, func(m frame) error {
		if e := json.NewEncoder(input).Encode(m); e != nil {
			return &deliveryError{e}
		}
		return nil
	})
	p.saveSettings = func(v sessionSettings) error { return saveSettings(dir, v) }
	p.approvalPolicy = s.mode
	p.nativeID = nativeID
	if interactive {
		p.status("terminal")
		emit(Event{Kind: "terminal", Text: s.Provider})
	} else {
		p.status("starting")
		if e := p.initialize(); e != nil {
			return "", nativeID, e
		}
	}
	initDeadline := time.NewTimer(25 * time.Second)
	defer initDeadline.Stop()
	for {
		select {
		case <-initDeadline.C:
			if p.state == "starting" {
				p.fail("CLI initialization timed out")
			}
		case msg, ok := <-lines:
			if !ok {
				lines = nil
				continue
			}
			if e := p.receive(msg); e != nil {
				return "", p.nativeID, e
			}
		case e := <-exited:
			exited = nil
			// The reader can have queued the final NDJSON frames just before process exit.
			if !interactive && lines != nil {
				for msg := range lines {
					if err := p.receive(msg); err != nil {
						return "", p.nativeID, err
					}
				}
			}
			if interactive && structured(s.Provider) && p.nativeID != "" && e == nil {
				return "conversation", p.nativeID, nil
			}
			if e != nil {
				return "", p.nativeID, fmt.Errorf("%s exited: %w", s.Provider, e)
			}
			return "close", p.nativeID, nil
		case sub := <-inbox:
			a := sub.action
			encoded, _ := json.Marshal(a)
			fingerprint := sha256.Sum256(encoded)
			var actionErr error
			switchTo := ""
			if prior, ok := seen[a.ID]; ok {
				if prior != fingerprint {
					actionErr = errors.New("action ID already used")
				}
				sub.reply <- actionErr
				continue
			}
			if len(seen) >= 65536 {
				actionErr = errors.New("session action limit reached")
			} else {
				switch a.Kind {
				case "shell-input":
					if s.Provider != "shell" || !interactive {
						actionErr = errors.New("shell required")
					} else {
						root := filepath.Dir(filepath.Dir(receiptDir))
						actionErr = deliverOnce(receiptDir, a, func() error { return shellInput(ctx, root, s.ID, a) })
					}
				case "close":
					switchTo = "close"
				case "terminal":
					if !interactive {
						if p.state == "working" {
							actionErr = errors.New("finish or interrupt the turn before switching to terminal")
						} else {
							switchTo = "terminal"
						}
					}
				default:
					if interactive {
						actionErr = errors.New("session is in terminal mode")
					} else {
						if a.Kind == "send" || a.Kind == "answer" {
							actionErr = deliverOnce(receiptDir, a, func() error { return p.action(a) })
						} else {
							actionErr = p.action(a)
						}
					}
				}
			}
			if actionErr == nil {
				seen[a.ID] = fingerprint
			}
			sub.reply <- actionErr
			if switchTo != "" {
				return switchTo, p.nativeID, nil
			}
		}
	}
}
