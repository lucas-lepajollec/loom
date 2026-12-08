package loom

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const nodeLaunchdLabel = "com.loom.node"

func nodeUnitValue(value string) (string, error) {
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", errors.New("invalid service value")
	}
	value = strings.ReplaceAll(value, "%", "%%")
	value = strings.ReplaceAll(value, "$", "$$")
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\"", "\\\"")
	return "\"" + value + "\"", nil
}

func nodePlistEscape(value string) (string, error) {
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", errors.New("invalid service value")
	}
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(value)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func engineWorkerUnit(exe, home, listen string) (string, error) {
	values := []string{exe, home, listen}
	for i, v := range values {
		q, err := nodeUnitValue(v)
		if err != nil {
			return "", err
		}
		values[i] = q
	}
	return fmt.Sprintf(`[Unit]
Description=Loom engine node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s node serve --home %s --listen %s
Restart=on-failure
RestartSec=3
KillMode=control-group
UMask=0077

[Install]
WantedBy=default.target
`, values[0], values[1], values[2]), nil
}

func engineWorkerLaunchdPlist(exe, home, listen string) (string, error) {
	logPath := filepath.Join(home, "loom-node.log")
	values := []string{exe, home, listen, logPath}
	for i, v := range values {
		esc, err := nodePlistEscape(v)
		if err != nil {
			return "", err
		}
		values[i] = esc
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>node</string>
		<string>serve</string>
		<string>--home</string>
		<string>%s</string>
		<string>--listen</string>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>Umask</key>
	<integer>63</integer>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, nodeLaunchdLabel, values[0], values[1], values[2], values[3], values[3]), nil
}

func nodeLaunchdPlistPath() (string, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(userHome, "Library", "LaunchAgents", nodeLaunchdLabel+".plist"), nil
}

func installEngineWorker(home, listen string) error {
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || os.Geteuid() == 0 {
		return errors.New("node install requires a Linux or macOS user session, without sudo")
	}
	if _, err := readNodeToken(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		body, err := engineWorkerLaunchdPlist(exe, home, listen)
		if err != nil {
			return err
		}
		path, err := nodeLaunchdPlistPath()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			return err
		}
		if err := putStr(bkState, "node_listener", listen); err != nil {
			return err
		}
		fmt.Printf("Installed %s. Start explicitly with: launchctl load -w %s\n", path, path)
		return nil
	}
	body, err := engineWorkerUnit(exe, home, listen)
	if err != nil {
		return err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(config, "systemd", "user")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dir, "loom-node.service")
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		return err
	}
	cmd := exec.Command("systemctl", "--user", "daemon-reload")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	if err := putStr(bkState, "node_listener", listen); err != nil {
		return err
	}
	fmt.Printf("Installed %s. Start explicitly with: systemctl --user enable --now loom-node\n", path)
	return nil
}

// The listener belongs to the node service, not llama-server's private front.
func handleNodeNetwork(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "managed": true, "status": map[string]any{"host": webBound.host, "port": webBound.port, "exposed": !localLoopbackHost(webBound.host), "url": "http://" + r.Host + "/v1", "hint": "Change the listener with loom node listen lan|ADDR:PORT|local."}})
}
