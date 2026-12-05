package loom

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/brain"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
)

// A bot uses Loom's tools through the MCP gateway with its own key, written
// in the bot's own MCP settings. What it may do is set per area. On top of
// that, the person may copy some of what Loom owns to the bot's machine (the
// second brain, the skills, chosen connections), so the bot keeps working
// when Loom does not answer. The bot's memory and conversations belong to its
// engine: Loom never copies them.

// botSync is the sync settings and last state of one bot.
type botSync struct {
	// Mode is "tools" (Loom's tools only) or "copy" (tools and a local copy).
	Mode        string            `json:"mode"`
	Brain       bool              `json:"brain"`
	Skills      bool              `json:"skills"`
	Connections []string          `json:"connections"`
	Access      map[string]string `json:"access"`
	// GatewayURL is Loom's address as the bot's machine reaches it.
	GatewayURL string `json:"gateway_url,omitempty"`
	TokenHash  string `json:"token_hash,omitempty"`
	Linked     int64  `json:"linked,omitempty"`
	// Copied lists the connections last written in the bot's settings, so a
	// connection taken out of the list is removed there too.
	Copied    []string      `json:"copied,omitempty"`
	LastSync  int64         `json:"last_sync,omitempty"`
	LastError string        `json:"last_error,omitempty"`
	Items     []botSyncItem `json:"items,omitempty"`
}

// botSyncItem is the result of the last sync for one copied element.
type botSyncItem struct {
	Kind    string `json:"kind"` // brain | skills | connection | guide
	Name    string `json:"name"`
	Detail  string `json:"detail,omitempty"`
	Error   string `json:"error,omitempty"`
	Note    string `json:"note,omitempty"`    // why a read-only copy replaced the Git clone
	Pending int    `json:"pending,omitempty"` // writes made on the bot's copy, not yet back
}

// Access areas and levels. full: as any agent of Loom; ask: reads allowed,
// each write waits for the person's approval in Loom; read: writes refused;
// off: nothing.
var botAccessAreas = []string{"brain", "memory", "machines", "connections", "agents"}

var botAccessDefault = map[string]string{"brain": "full", "memory": "full", "machines": "ask", "connections": "ask", "agents": "ask"}

func validBotAccess(level string) bool {
	switch level {
	case "full", "ask", "read", "off":
		return true
	}
	return false
}

func botSyncKey(id string) string { return "bot_sync:" + id }

var botSyncMu sync.Mutex

func loadBotSync(id string) botSync {
	var s botSync
	_ = getStoreJSON(bkState, botSyncKey(id), &s)
	if s.Mode != "copy" {
		s.Mode = "tools"
	}
	if s.Access == nil {
		s.Access = map[string]string{}
	}
	for _, a := range botAccessAreas {
		if !validBotAccess(s.Access[a]) {
			s.Access[a] = botAccessDefault[a]
		}
	}
	if s.Connections == nil {
		s.Connections = []string{}
	}
	return s
}

func saveBotSync(id string, s botSync) error { return putJSON(bkState, botSyncKey(id), s) }

func updateBotSync(id string, fn func(*botSync)) (botSync, error) {
	botSyncMu.Lock()
	defer botSyncMu.Unlock()
	s := loadBotSync(id)
	fn(&s)
	return s, saveBotSync(id, s)
}

func deleteBotSync(id string) {
	botSyncMu.Lock()
	defer botSyncMu.Unlock()
	_ = saveBotSync(id, botSync{})
}

// --- the bot's key to the gateway ---

const botTokenPrefix = "lm_bot_"

type botScopeKey struct{}

// lookupBotBearer finds the bot whose own gateway key the request carries.
func lookupBotBearer(r *http.Request) (Bot, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 8 || !strings.EqualFold(auth[:7], "Bearer ") {
		return Bot{}, false
	}
	tok := strings.TrimSpace(auth[7:])
	if !strings.HasPrefix(tok, botTokenPrefix) {
		return Bot{}, false
	}
	hash := hashWebKey(tok)
	for _, b := range loadBots() {
		if s := loadBotSync(b.ID); s.TokenHash != "" && s.TokenHash == hash {
			return b, true
		}
	}
	return Bot{}, false
}

func withBotScope(ctx context.Context, b Bot) context.Context {
	return context.WithValue(ctx, botScopeKey{}, b)
}

func botFromContext(ctx context.Context) (Bot, bool) {
	b, ok := ctx.Value(botScopeKey{}).(Bot)
	return b, ok && b.ID != ""
}

var botReadTools = map[string]bool{
	"brain_search": true, "brain_pack": true, "brain_read": true, "list_skills": true, "read_skill": true, "search_discussions": true,
	"memory_index": true, "memory_read": true, "list_memory": true,
	"loom_machines":         true,
	"loom_subagent_catalog": true, "loom_subagent_list": true, "loom_subagent_read": true, "loom_subagent_wait": true, "loom_board_read": true,
	mcpListTool: true, mcpSearchTool: true, mcpDescribeTool: true, connHistoryTool: true,
}

// botToolArea says which access area a gateway tool belongs to, and whether
// it only reads. Status tools belong to none.
func botToolArea(name string) (string, bool) {
	read := botReadTools[name]
	switch {
	case name == "loom_overview" || name == "loom_gateway_status":
		return "", true
	case strings.HasPrefix(name, "brain_"), name == "list_skills", name == "read_skill", name == "search_discussions", name == "loom_skill_edit":
		return "brain", read
	case strings.HasPrefix(name, "memory_"), name == "remember", name == "update_memory", name == "forget_memory", name == "list_memory":
		return "memory", read
	case name == "loom_machines", name == "loom_machine_run", name == "loom_preview_open":
		return "machines", read
	case strings.HasPrefix(name, "loom_subagent_"), strings.HasPrefix(name, "loom_board_"):
		return "agents", read
	}
	return "connections", read
}

// authorizeBotTool applies the bot's access before Loom's own policy: an
// area turned off refuses, a read-only area refuses writes, and an area set
// to ask waits for the person's approval of each write.
func authorizeBotTool(ctx context.Context, b Bot, name string, args []byte) error {
	area, read := botToolArea(name)
	if area == "" {
		return nil
	}
	level := loadBotSync(b.ID).Access[area]
	switch {
	case level == "off":
		return errors.New(b.Name + " has no access to " + area + " in Loom")
	case level == "read" && !read:
		return errors.New(b.Name + " may only read " + area + " in Loom")
	case level == "ask" && !read:
		in := sessionPolicyInput(RuntimeSession{}, "mcp.tool:loom/"+name, policy.Confirm)
		in.AgentID = "bot:" + b.ID
		in.Detail = truncateRunes(b.Name+" · "+name+"\n"+string(args), 2000)
		mgr, _ := policyTurn(ctx)
		return authorizeMCPPolicy(ctx, mgr, in, true)
	}
	return nil
}

// --- engines that take Loom's tools and a local copy ---

// botLoomLink is an engine whose MCP settings Loom may write (with the
// person's action) and where Loom may copy what it owns.
type botLoomLink interface {
	// LinkLoom writes Loom's gateway with the bot's key in the bot's own MCP
	// settings; an empty url removes it.
	LinkLoom(ctx context.Context, gatewayURL, token string) error
	// LoomLink reads which gateway the bot's settings name, whether it is
	// this bot's own key, and whether the bot's machine reaches it.
	LoomLink(ctx context.Context) (botLinkState, error)
	// Copy writes the plan on the bot's machine and reports each element.
	Copy(ctx context.Context, plan botCopyPlan) []botSyncItem
	// Soul reads and writes the bot's personality.
	Soul(ctx context.Context) (string, error)
	SetSoul(ctx context.Context, text string) error
}

type botLinkState struct {
	URL       string `json:"url,omitempty"`
	Own       bool   `json:"own"`       // the settings carry this bot's own key
	Reachable bool   `json:"reachable"` // the bot's machine reaches the gateway
	Error     string `json:"error,omitempty"`
}

// botCopyPlan is what one sync writes on the bot's machine.
type botCopyPlan struct {
	Brain       []botBrainCopy
	Skills      []byte // tar.gz of the skills, one folder each; nil: remove the copy
	SkillCount  int
	Connections map[string]MCPServerConfig // nil entries are removed
	Remove      []string                   // connections copied before, not chosen now
	Guide       string                     // the skill that tells the bot where its copy is
}

type botBrainCopy struct {
	ID, Label string
	Remote    string // a Git remote the bot clones and pulls
	Branch    string
	Archive   []byte // a read-only copy of the files, when there is no clone
	Error     string // could not be prepared
}

const (
	botCopyMaxArchive = 4 << 20
	botCopyMaxFile    = 512 << 10
)

// buildBotCopyPlan prepares the elements the settings ask for.
func buildBotCopyPlan(b Bot, s botSync) botCopyPlan {
	plan := botCopyPlan{Connections: map[string]MCPServerConfig{}}
	if s.Mode != "copy" {
		for _, n := range s.Copied {
			plan.Remove = append(plan.Remove, n)
		}
		return plan
	}
	if s.Brain {
		sources, _ := theBrain().storage.LoadSources()
		for _, src := range sources {
			if src.Secondary {
				continue
			}
			c := botBrainCopy{ID: src.ID, Label: firstNonEmpty(src.Label, src.ID), Branch: src.Branch}
			remote := strings.TrimSpace(src.Remote)
			if remote == "" {
				remote = localGitRemote(src.Path)
			}
			remote = expandSSHAlias(remote)
			if remote != "" {
				if u, err := url.Parse(remote); err == nil && u.User != nil {
					if _, hasPass := u.User.Password(); hasPass {
						c.Error = "its Git address carries credentials; give the bot's machine its own access"
						remote = ""
					}
				}
				c.Remote = remote
			}
			// The read-only copy also stands in when the bot's machine cannot
			// clone the remote.
			archive, msg := tarFolder(src.Path, func(rel string) bool { return strings.HasSuffix(strings.ToLower(rel), ".md") })
			if c.Remote == "" && c.Error == "" {
				c.Error = msg
			}
			c.Archive = archive
			plan.Brain = append(plan.Brain, c)
		}
	}
	if s.Skills {
		plan.Skills, plan.SkillCount = tarSkills(listCapabilities())
	}
	chosen := map[string]bool{}
	if len(s.Connections) > 0 {
		all, _ := LoadMCPConfig()
		for _, n := range s.Connections {
			if cfg, ok := all[n]; ok {
				plan.Connections[n] = cfg
				chosen[n] = true
			}
		}
	}
	for _, n := range s.Copied {
		if !chosen[n] {
			plan.Remove = append(plan.Remove, n)
		}
	}
	return plan
}

func localGitRemote(dir string) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// expandSSHAlias turns host:path, where host is an alias of this machine's
// SSH settings, into an ssh:// address the bot's machine understands.
func expandSSHAlias(remote string) string {
	if remote == "" || strings.Contains(remote, "://") {
		return remote
	}
	hostPart, repo, ok := strings.Cut(remote, ":")
	if !ok || hostPart == "" || strings.ContainsAny(hostPart, "/\\") || strings.HasPrefix(repo, "/") && len(hostPart) == 1 {
		return remote
	}
	user, host, hasUser := strings.Cut(hostPart, "@")
	if !hasUser {
		host, user = user, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ssh", "-G", host).Output()
	if err != nil {
		return remote
	}
	cfg := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			cfg[k] = v
		}
	}
	name, port := firstNonEmpty(cfg["hostname"], host), firstNonEmpty(cfg["port"], "22")
	if user == "" {
		user = cfg["user"]
	}
	if name == host && port == "22" {
		return remote
	}
	u := url.URL{Scheme: "ssh", Host: net.JoinHostPort(name, port), Path: "/" + strings.TrimPrefix(repo, "/")}
	if user != "" {
		u.User = url.User(user)
	}
	return u.String()
}

var botCopySkip = map[string]bool{".git": true, "node_modules": true, ".obsidian": true, ".loom": true, ".venv": true, "__pycache__": true, ".ssh": true, ".gnupg": true, ".aws": true, "vendor": true, "dist": true, "build": true}

// tarFolder packs the regular files of dir that keep says so, within the
// copy limits.
func tarFolder(dir string, keep func(rel string) bool) ([]byte, string) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	err := addToTar(tw, dir, "", keep, &buf)
	if cerr := tw.Close(); err == nil {
		err = cerr
	}
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err.Error()
	}
	if buf.Len() > botCopyMaxArchive {
		return nil, "too large to copy without a Git remote"
	}
	return buf.Bytes(), ""
}

func addToTar(tw *tar.Writer, dir, prefix string, keep func(string) bool, size *bytes.Buffer) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && (botCopySkip[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || brain.IsCredentialFile(d.Name()) || (keep != nil && !keep(rel)) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > botCopyMaxFile {
			return nil
		}
		if size.Len() > botCopyMaxArchive {
			return errors.New("too large to copy")
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		hdr := &tar.Header{Name: filepath.ToSlash(filepath.Join(prefix, rel)), Mode: int64(info.Mode().Perm() | 0o600), Size: info.Size(), ModTime: info.ModTime()}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = io.Copy(tw, io.LimitReader(f, info.Size()))
		return err
	})
}

// tarSkills packs each skill's folder under its own name.
func tarSkills(skills []Capability) ([]byte, int) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	used, n := map[string]bool{}, 0
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	for _, c := range skills {
		if c.Dir == "" {
			continue
		}
		name := filepath.Base(c.Dir)
		if !hermesProfileName.MatchString(strings.ToLower(name)) || used[name] {
			continue
		}
		if _, err := os.Stat(filepath.Join(c.Dir, "SKILL.md")); err != nil {
			continue
		}
		if addToTar(tw, c.Dir, name, nil, &buf) != nil {
			break
		}
		used[name] = true
		n++
	}
	_ = tw.Close()
	_ = gz.Close()
	if n == 0 {
		return nil, 0
	}
	return buf.Bytes(), n
}

// botGuide is the skill written next to the copy: it tells the bot to use
// Loom's tools while they answer, and where its copy is otherwise.
func botGuide(b Bot, plan botCopyPlan, home string) string {
	var sb strings.Builder
	sb.WriteString("---\nname: loom-offline\ndescription: Where Loom's second brain and skills are on this machine when Loom's tools do not answer.\n---\n\n")
	sb.WriteString("# Working without Loom\n\nUse Loom's tools (the `loom` MCP server) while they answer. When they fail or time out, keep working with the copy on this machine:\n\n")
	if len(plan.Brain) > 0 {
		sb.WriteString("- Second brain: `" + home + "/loom/brain/<source>/`. Search it with `grep -rn`.")
		sb.WriteString(" A source that is a Git clone takes your writes: commit them and `git push`; if the push fails, leave the commit, Loom sends it at the next sync. Other sources are read-only copies.\n")
	}
	if plan.SkillCount > 0 {
		sb.WriteString("- Loom's skills are in your skills, under `loom/`.\n")
	}
	if len(plan.Connections) > 0 {
		names := make([]string, 0, len(plan.Connections))
		for n := range plan.Connections {
			names = append(names, "`loom-"+n+"`")
		}
		sort.Strings(names)
		sb.WriteString("- These connections are your own MCP servers too: " + strings.Join(names, ", ") + ".\n")
	}
	sb.WriteString("\nWhen Loom answers again, go back to its tools.\n")
	return sb.String()
}

// runBotSync copies what the settings ask for and records the result.
func runBotSync(ctx context.Context, b Bot) (botSync, error) {
	a, err := openBot(b)
	if err != nil {
		return botSync{}, err
	}
	link, ok := a.(botLoomLink)
	if !ok || b.Machine == "" {
		return botSync{}, errBotUnsupported
	}
	s := loadBotSync(b.ID)
	plan := buildBotCopyPlan(b, s)
	items := link.Copy(ctx, plan)
	copied := []string{}
	for n := range plan.Connections {
		copied = append(copied, n)
	}
	for _, it := range items {
		if it.Kind == "connection" && it.Error != "" {
			copied = append(copied, it.Name) // keep it listed so a later sync removes it
		}
	}
	sort.Strings(copied)
	var firstErr string
	for _, it := range items {
		if it.Error != "" && firstErr == "" {
			firstErr = it.Name + ": " + it.Error
		}
	}
	return updateBotSync(b.ID, func(x *botSync) {
		x.Copied = copied
		x.LastSync = time.Now().Unix()
		x.LastError = firstErr
		x.Items = items
	})
}

var botSyncRunning sync.Map

// startBotSyncLoop syncs the bots that keep a local copy every 30 minutes.
var botSyncLoopOnce sync.Once

func startBotSyncLoop() {
	botSyncLoopOnce.Do(func() {
		go func() {
			t := time.NewTicker(30 * time.Minute)
			defer t.Stop()
			for range t.C {
				for _, b := range loadBots() {
					if loadBotSync(b.ID).Mode != "copy" {
						continue
					}
					if _, busy := botSyncRunning.LoadOrStore(b.ID, true); busy {
						continue
					}
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
					_, _ = runBotSync(ctx, b)
					cancel()
					botSyncRunning.Delete(b.ID)
				}
			}
		}()
	})
}

// --- HTTP ---

type botSyncView struct {
	botSync
	TokenHash  string          `json:"token_hash,omitempty"`
	Link       *botLinkState   `json:"link,omitempty"`
	Supported  bool            `json:"supported"`
	Running    bool            `json:"running"`
	Choices    []botConnPick   `json:"connections_available"`
	Sources    []botSourcePick `json:"sources"`
	SkillCount int             `json:"skill_count"`
	SuggestURL string          `json:"suggest_url"`
}

type botConnPick struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"` // http | stdio
	Secrets bool   `json:"secrets"`
}

type botSourcePick struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Git   bool   `json:"git"`
}

// GET /api/bots/{id}/sync → settings, state and what can be copied.
// POST → change settings: mode, brain, skills, connections, access, gateway_url.
func handleBotSync(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if r.Method == http.MethodPost {
		var req struct {
			Mode        *string           `json:"mode"`
			Brain       *bool             `json:"brain"`
			Skills      *bool             `json:"skills"`
			Connections *[]string         `json:"connections"`
			Access      map[string]string `json:"access"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		_, err := updateBotSync(b.ID, func(s *botSync) {
			if req.Mode != nil && (*req.Mode == "tools" || *req.Mode == "copy") {
				s.Mode = *req.Mode
			}
			if req.Brain != nil {
				s.Brain = *req.Brain
			}
			if req.Skills != nil {
				s.Skills = *req.Skills
			}
			if req.Connections != nil {
				all, _ := LoadMCPConfig()
				list := []string{}
				for _, n := range *req.Connections {
					if _, ok := all[n]; ok {
						list = append(list, n)
					}
				}
				s.Connections = list
			}
			for k, v := range req.Access {
				if _, ok := botAccessDefault[k]; ok && validBotAccess(v) {
					s.Access[k] = v
				}
			}
		})
		if err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	}
	s := loadBotSync(b.ID)
	v := botSyncView{botSync: s, SuggestURL: suggestGatewayURL(r, s)}
	_, running := botSyncRunning.Load(b.ID)
	v.Running = running
	if link, ok := a.(botLoomLink); ok && b.Machine != "" {
		v.Supported = true
		if r.Method == http.MethodGet && r.URL.Query().Get("state") == "1" {
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			st, err := link.LoomLink(ctx)
			cancel()
			if err != nil {
				st.Error = err.Error()
			}
			v.Link = &st
		}
	}
	all, _ := LoadMCPConfig()
	for n, cfg := range all {
		kind := "stdio"
		if cfg.URL != "" {
			kind = "http"
		}
		v.Choices = append(v.Choices, botConnPick{Name: n, Kind: kind, Secrets: len(cfg.Env) > 0 || len(cfg.Headers) > 0})
	}
	sort.Slice(v.Choices, func(i, j int) bool { return v.Choices[i].Name < v.Choices[j].Name })
	sources, _ := theBrain().storage.LoadSources()
	for _, src := range sources {
		if !src.Secondary {
			v.Sources = append(v.Sources, botSourcePick{ID: src.ID, Label: firstNonEmpty(src.Label, src.ID), Git: strings.TrimSpace(src.Remote) != "" || localGitRemote(src.Path) != ""})
		}
	}
	for _, c := range listCapabilities() {
		if c.Dir != "" {
			v.SkillCount++
		}
	}
	sendJSON(w, 200, map[string]any{"ok": true, "sync": v})
}

// suggestGatewayURL is Loom's gateway as the bot's machine should reach it:
// the saved one, else the address the browser uses when it is not local.
func suggestGatewayURL(r *http.Request, s botSync) string {
	if s.GatewayURL != "" {
		return s.GatewayURL
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		if ip := net.ParseIP(h); h == "localhost" || (ip != nil && ip.IsLoopback()) {
			return ""
		}
	}
	if host == "" {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + host + "/mcp/loom"
}

// POST /api/bots/{id}/sync/link {url} gives the bot its own key and writes
// Loom's gateway in its MCP settings; {unlink:true} removes both.
func handleBotSyncLink(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		URL    string `json:"url"`
		Unlink bool   `json:"unlink"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	link, ok := a.(botLoomLink)
	if !ok || b.Machine == "" {
		botError(w, errBotUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if req.Unlink {
		if err := link.LinkLoom(ctx, "", ""); err != nil {
			botError(w, err)
			return
		}
		_, _ = updateBotSync(b.ID, func(s *botSync) { s.TokenHash, s.Linked = "", 0 })
		sendJSON(w, 200, map[string]any{"ok": true})
		return
	}
	u, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "give Loom's address as the bot's machine reaches it, like http://192.168.1.10:2510"})
		return
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/mcp/loom"
	}
	u.RawQuery, u.Fragment = "", ""
	token := botTokenPrefix + randomHexID(24)
	if err := link.LinkLoom(ctx, u.String(), token); err != nil {
		botError(w, err)
		return
	}
	s, err := updateBotSync(b.ID, func(s *botSync) {
		s.TokenHash, s.GatewayURL, s.Linked = hashWebKey(token), u.String(), time.Now().Unix()
	})
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	st, _ := link.LoomLink(ctx)
	sendJSON(w, 200, map[string]any{"ok": true, "linked": s.Linked, "link": st})
}

// POST /api/bots/{id}/sync/run copies now.
func handleBotSyncRun(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	if _, busy := botSyncRunning.LoadOrStore(b.ID, true); busy {
		sendJSON(w, 409, map[string]any{"ok": false, "error": "a sync is already running"})
		return
	}
	defer botSyncRunning.Delete(b.ID)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	s, err := runBotSync(ctx, b)
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "sync": s})
}

// GET/POST /api/bots/{id}/soul reads or writes the bot's personality.
func handleBotSoul(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	link, ok := a.(botLoomLink)
	if !ok || b.Machine == "" {
		botError(w, errBotUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if r.Method == http.MethodPost {
		var req struct {
			Text string `json:"text"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		if len(req.Text) > 64<<10 {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "the personality is too long"})
			return
		}
		if err := link.SetSoul(ctx, req.Text); err != nil {
			botError(w, err)
			return
		}
	}
	text, err := link.Soul(ctx)
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "text": text})
}
