package loom

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// SSH topology observer: inspects ONLY public SSH metadata (~/.ssh/config host
// aliases, public key fingerprints/comments, authorized_keys fingerprints) across
// this host and paired Loom Nodes. Private key files are NEVER read.

type sshConfigEntry struct {
	Alias        string `json:"alias"`
	HostName     string `json:"hostname"`
	User         string `json:"user,omitempty"`
	Port         string `json:"port,omitempty"`
	IdentityKey  string `json:"identity_key,omitempty"` // basename only, never private material
	ProxyJump    string `json:"proxy_jump,omitempty"`
	TargetID     string `json:"target_machine_id,omitempty"`
	TargetName   string `json:"target_machine_name,omitempty"`
	KeyVerified  bool   `json:"key_verified,omitempty"`
}

type sshPublicKeyMeta struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
}

type sshMachineReport struct {
	MachineID      string             `json:"machine_id"`
	MachineName    string             `json:"machine_name"`
	Hostname       string             `json:"hostname"`
	HostIP         string             `json:"host_ip,omitempty"`
	Online         bool               `json:"online"`
	Error          string             `json:"error,omitempty"`
	Outbound       []sshConfigEntry   `json:"outbound"`
	PublicKeys     []sshPublicKeyMeta `json:"public_keys"`
	AuthorizedKeys []sshPublicKeyMeta `json:"authorized_keys"`
	CheckedAt      int64              `json:"checked_at"`
}

func sshKeyFingerprint(line string) (sshPublicKeyMeta, bool) {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) < 2 {
		return sshPublicKeyMeta{}, false
	}
	// Skip optional authorized_keys options prefix before key type
	idx := 0
	for idx < len(fields) && !strings.HasPrefix(fields[idx], "ssh-") && !strings.HasPrefix(fields[idx], "ecdsa-") && !strings.HasPrefix(fields[idx], "sk-") {
		idx++
	}
	if idx+1 >= len(fields) {
		return sshPublicKeyMeta{}, false
	}
	keyType := fields[idx]
	raw, err := base64.StdEncoding.DecodeString(fields[idx+1])
	if err != nil || len(raw) == 0 {
		return sshPublicKeyMeta{}, false
	}
	sum := sha256.Sum256(raw)
	fp := "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
	comment := ""
	if idx+2 < len(fields) {
		comment = strings.Join(fields[idx+2:], " ")
	}
	return sshPublicKeyMeta{Type: keyType, Fingerprint: fp, Comment: comment}, true
}

func parseSSHConfigFile(path string) []sshConfigEntry {
	f, err := os.Open(path)
	if err != nil {
		return []sshConfigEntry{}
	}
	defer f.Close()
	entries := []sshConfigEntry{}
	var current []int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.ToLower(fields[0])
		val := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
		val = strings.TrimLeft(val, " \t=")
		val = strings.TrimSpace(val)

		if key == "host" {
			current = nil
			for _, alias := range strings.Fields(val) {
				if strings.ContainsAny(alias, "*?!") {
					continue
				}
				entries = append(entries, sshConfigEntry{Alias: alias, Port: "22"})
				current = append(current, len(entries)-1)
			}
			continue
		}
		for _, idx := range current {
			switch key {
			case "hostname":
				if entries[idx].HostName == "" {
					entries[idx].HostName = val
				}
			case "user":
				if entries[idx].User == "" {
					entries[idx].User = val
				}
			case "port":
				entries[idx].Port = val
			case "identityfile":
				if entries[idx].IdentityKey == "" {
					entries[idx].IdentityKey = filepath.Base(val)
				}
			case "proxyjump":
				if entries[idx].ProxyJump == "" {
					entries[idx].ProxyJump = val
				}
			}
		}
	}
	return entries
}

func probeLocalSSH() sshMachineReport {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	sshDir := filepath.Join(home, ".ssh")

	report := sshMachineReport{
		MachineID:      "local",
		MachineName:    host,
		Hostname:       host,
		HostIP:         localIP(),
		Online:         true,
		Outbound:       parseSSHConfigFile(filepath.Join(sshDir, "config")),
		PublicKeys:     []sshPublicKeyMeta{},
		AuthorizedKeys: []sshPublicKeyMeta{},
		CheckedAt:      time.Now().UnixMilli(),
	}

	// Read ONLY .pub files (never private keys)
	if dirEntries, err := os.ReadDir(sshDir); err == nil {
		for _, d := range dirEntries {
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".pub") {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(sshDir, d.Name())); err == nil {
				if meta, ok := sshKeyFingerprint(string(b)); ok {
					meta.Name = strings.TrimSuffix(d.Name(), ".pub")
					report.PublicKeys = append(report.PublicKeys, meta)
				}
			}
		}
	}
	sort.Slice(report.PublicKeys, func(i, j int) bool { return report.PublicKeys[i].Name < report.PublicKeys[j].Name })

	// Read authorized_keys fingerprints/comments only
	if b, err := os.ReadFile(filepath.Join(sshDir, "authorized_keys")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if meta, ok := sshKeyFingerprint(line); ok {
				report.AuthorizedKeys = append(report.AuthorizedKeys, meta)
			}
		}
	}
	return report
}

// Node endpoint: GET /api/node/ssh
func handleNodeSSH(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "report": probeLocalSSH()})
}

func collectSSHReports(ctx context.Context) []sshMachineReport {
	machines := loadRemoteMachines()
	reports := make([]sshMachineReport, 1+len(machines))
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		reports[0] = probeLocalSSH()
	}()

	for i, m := range machines {
		wg.Add(1)
		go func(idx int, rm RemoteMachine) {
			defer wg.Done()
			rep := sshMachineReport{
				MachineID:      rm.ID,
				MachineName:    rm.Name,
				Hostname:       rm.Hostname,
				HostIP:         rm.Host,
				Outbound:       []sshConfigEntry{},
				PublicKeys:     []sshPublicKeyMeta{},
				AuthorizedKeys: []sshPublicKeyMeta{},
				CheckedAt:      time.Now().UnixMilli(),
			}
			var resp struct {
				OK     bool             `json:"ok"`
				Report sshMachineReport `json:"report"`
			}
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			err := nodeMachineJSON(cctx, rm, http.MethodGet, "/api/node/ssh", nil, &resp)
			cancel()
			if err != nil {
				rep.Error = err.Error()
			} else if resp.OK {
				rep = resp.Report
				rep.MachineID = rm.ID
				if rm.Name != "" {
					rep.MachineName = rm.Name
				}
				if rep.HostIP == "" {
					rep.HostIP = rm.Host
				}
				rep.Online = true
			}
			reports[idx+1] = rep
		}(i, m)
	}
	wg.Wait()

	// Cross-correlate outbound SSH entries with known machines & authorized_keys
	authByMachine := map[string]map[string]bool{}
	matchHost := map[string]*sshMachineReport{}
	for i := range reports {
		rep := &reports[i]
		authSet := map[string]bool{}
		for _, ak := range rep.AuthorizedKeys {
			authSet[ak.Fingerprint] = true
		}
		authByMachine[rep.MachineID] = authSet
		for _, k := range []string{rep.Hostname, rep.MachineName, rep.HostIP} {
			if low := strings.ToLower(strings.TrimSpace(k)); low != "" {
				matchHost[low] = rep
			}
		}
	}

	for i := range reports {
		pubByName := map[string]string{}
		for _, pk := range reports[i].PublicKeys {
			pubByName[pk.Name] = pk.Fingerprint
		}
		for j := range reports[i].Outbound {
			entry := &reports[i].Outbound[j]
			target := matchHost[strings.ToLower(entry.HostName)]
			if target == nil {
				target = matchHost[strings.ToLower(entry.Alias)]
			}
			if target != nil {
				entry.TargetID = target.MachineID
				entry.TargetName = target.MachineName
				if fp, ok := pubByName[entry.IdentityKey]; ok && authByMachine[target.MachineID][fp] {
					entry.KeyVerified = true
				} else if entry.IdentityKey == "" {
					for _, fp := range pubByName {
						if authByMachine[target.MachineID][fp] {
							entry.KeyVerified = true
							break
						}
					}
				}
			}
		}
	}

	return reports
}

// Hub endpoint: GET /api/machines/ssh (builds cross-machine SSH topology)
func handleMachinesSSH(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "machines": collectSSHReports(r.Context())})
}
