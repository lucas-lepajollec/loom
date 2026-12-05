package loom

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Hermes side of the sync: Loom's gateway in the profile's mcp_servers, the
// copy under <profile>/loom/ and <profile>/skills/loom/, and SOUL.md. Every
// write goes through the bot machine's Loom node, in commands of at most
// 2000 bytes: larger files travel in base64 chunks.

func (h *hermesBot) runFor(ctx context.Context, script string, seconds int) (string, error) {
	if h.bot.Machine == "" {
		return "", errBotUnsupported
	}
	res, err := runMachineCommand(ctx, machineRunArgs{Machine: h.bot.Machine, Command: script, TimeoutSeconds: seconds})
	if err != nil {
		return "", err
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		return res.Output, errors.New(lastLine(res.Output))
	}
	return res.Output, nil
}

// prefix sets $d to the profile's folder.
func (h *hermesBot) prefix() (string, error) {
	dir, err := h.profileDir()
	if err != nil {
		return "", err
	}
	return hermesHome + `d=` + dir + `; [ -d "$d" ] || { echo "profile not found" >&2; exit 1; }; `, nil
}

const hermesChunk = 1700

// upload sends data to a temporary file in the profile's folder and returns
// its path, as a shell word that uses $d.
func (h *hermesBot) upload(ctx context.Context, data []byte) (string, error) {
	pre, err := h.prefix()
	if err != nil {
		return "", err
	}
	tmp := `"$d/.loom-` + randomHexID(6) + `.part"`
	enc := base64.StdEncoding.EncodeToString(data)
	if _, err := h.run(ctx, pre+`: > `+tmp+` && chmod 600 `+tmp); err != nil {
		return "", err
	}
	for i := 0; i < len(enc); i += hermesChunk {
		end := min(i+hermesChunk, len(enc))
		if _, err := h.run(ctx, pre+`printf '%s' '`+enc[i:end]+`' >> `+tmp); err != nil {
			_, _ = h.run(ctx, pre+`rm -f `+tmp)
			return "", err
		}
	}
	return tmp, nil
}

// writeFile replaces rel (relative to the profile) with data, keeping the
// file's mode when it exists.
func (h *hermesBot) writeFile(ctx context.Context, rel string, data []byte) error {
	pre, err := h.prefix()
	if err != nil {
		return err
	}
	tmp, err := h.upload(ctx, data)
	if err != nil {
		return err
	}
	_, err = h.run(ctx, pre+`f="$d/`+rel+`"; mkdir -p "$(dirname "$f")" && base64 -d `+tmp+` > "$f.loomnew" && { [ -f "$f" ] && chmod --reference="$f" "$f.loomnew"; mv -f "$f.loomnew" "$f"; }; r=$?; rm -f `+tmp+` "$f.loomnew"; exit $r`)
	return err
}

func (h *hermesBot) readFile(ctx context.Context, rel string) ([]byte, error) {
	pre, err := h.prefix()
	if err != nil {
		return nil, err
	}
	out, err := h.run(ctx, pre+`f="$d/`+rel+`"; [ -f "$f" ] && head -c 262144 "$f" | base64 -w0; true`)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(out))
}

// --- mcp_servers in config.yaml ---

func yamlGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yamlSet(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
}

func yamlDelete(m *yaml.Node, key string) bool {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return true
		}
	}
	return false
}

func yamlValue(v any) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	return &n, nil
}

// editHermesMCP applies fn to the mcp_servers mapping of a config.yaml,
// keeping everything else.
func editHermesMCP(raw []byte, fn func(servers *yaml.Node) error) ([]byte, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return nil, errors.New("the bot's config.yaml could not be read")
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("the bot's config.yaml is not a mapping")
	}
	servers := yamlGet(root, "mcp_servers")
	if servers == nil || servers.Kind != yaml.MappingNode {
		servers = &yaml.Node{Kind: yaml.MappingNode}
		yamlSet(root, "mcp_servers", servers)
	}
	if err := fn(servers); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()
	return out.Bytes(), nil
}

// hermesLoomEntry finds the server in mcp_servers that is Loom's gateway:
// the one named loom, else any whose url ends in /mcp/loom.
func hermesLoomEntry(servers *yaml.Node) (name, addr, auth string) {
	pick := func(k string, v *yaml.Node) {
		if u := yamlGet(v, "url"); u != nil {
			name, addr = k, u.Value
			if a := yamlGet(yamlGet(v, "headers"), "Authorization"); a != nil {
				auth = a.Value
			}
		}
	}
	for i := 0; i+1 < len(servers.Content); i += 2 {
		k, v := servers.Content[i].Value, servers.Content[i+1]
		if u := yamlGet(v, "url"); u != nil && strings.HasSuffix(strings.TrimRight(u.Value, "/"), "/mcp/loom") {
			pick(k, v)
			if k == "loom" {
				break
			}
		}
	}
	return
}

func setHermesLoomLink(raw []byte, gatewayURL, token, oldHash string) ([]byte, error) {
	return editHermesMCP(raw, func(servers *yaml.Node) error {
		name, _, auth := hermesLoomEntry(servers)
		if gatewayURL == "" {
			// Remove only the entry that carries this bot's own key.
			if name != "" && strings.HasPrefix(auth, "Bearer "+botTokenPrefix) && (oldHash == "" || hashWebKey(strings.TrimPrefix(auth, "Bearer ")) == oldHash) {
				yamlDelete(servers, name)
			}
			return nil
		}
		if name == "" {
			name = "loom"
		}
		v, err := yamlValue(map[string]any{"url": gatewayURL, "headers": map[string]string{"Authorization": "Bearer " + token}, "timeout": 600})
		if err != nil {
			return err
		}
		yamlSet(servers, name, v)
		return nil
	})
}

// setHermesConnections writes Loom's chosen connections as loom-<name>
// servers and removes the ones no longer chosen.
func setHermesConnections(raw []byte, add map[string]MCPServerConfig, remove []string) ([]byte, error) {
	return editHermesMCP(raw, func(servers *yaml.Node) error {
		for _, n := range remove {
			yamlDelete(servers, "loom-"+n)
		}
		names := make([]string, 0, len(add))
		for n := range add {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			c := add[n]
			entry := map[string]any{}
			if c.URL != "" {
				entry["url"] = c.URL
				if len(c.Headers) > 0 {
					entry["headers"] = c.Headers
				}
			} else {
				entry["command"] = c.Command
				if len(c.Args) > 0 {
					entry["args"] = c.Args
				}
				if len(c.Env) > 0 {
					entry["env"] = c.Env
				}
			}
			v, err := yamlValue(entry)
			if err != nil {
				return err
			}
			yamlSet(servers, "loom-"+n, v)
		}
		return nil
	})
}

func (h *hermesBot) LinkLoom(ctx context.Context, gatewayURL, token string) error {
	raw, err := h.readFile(ctx, "config.yaml")
	if err != nil {
		return err
	}
	data, err := setHermesLoomLink(raw, gatewayURL, token, loadBotSync(h.bot.ID).TokenHash)
	if err != nil {
		return err
	}
	if bytes.Equal(data, raw) {
		return nil
	}
	return h.writeFile(ctx, "config.yaml", data)
}

func (h *hermesBot) LoomLink(ctx context.Context) (botLinkState, error) {
	var st botLinkState
	raw, err := h.readFile(ctx, "config.yaml")
	if err != nil {
		return st, err
	}
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil || len(doc.Content) == 0 {
		return st, nil
	}
	servers := yamlGet(doc.Content[0], "mcp_servers")
	_, addr, auth := hermesLoomEntry(servers)
	if addr == "" {
		return st, nil
	}
	st.URL = addr
	if tok, ok := strings.CutPrefix(auth, "Bearer "); ok && strings.HasPrefix(tok, botTokenPrefix) {
		st.Own = hashWebKey(tok) == loadBotSync(h.bot.ID).TokenHash
	}
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return st, nil
	}
	// Any HTTP answer means the bot's machine reaches Loom.
	out, _ := h.runFor(ctx, `curl -s -o /dev/null -m 6 -w '%{http_code}' -X POST `+shellQuote(u.String())+` 2>/dev/null || echo 000`, 15)
	code, _ := strconv.Atoi(strings.TrimSpace(lastLine(out)))
	st.Reachable = code > 0
	return st, nil
}

// --- the copy ---

func (h *hermesBot) Copy(ctx context.Context, plan botCopyPlan) []botSyncItem {
	var items []botSyncItem
	fail := func(kind, name string, err error) {
		items = append(items, botSyncItem{Kind: kind, Name: name, Error: err.Error()})
	}
	pre, err := h.prefix()
	if err != nil {
		fail("guide", "profile", err)
		return items
	}
	home, err := h.run(ctx, pre+`cd "$d" && pwd`)
	if err != nil {
		fail("guide", "profile", err)
		return items
	}
	home = strings.TrimSpace(lastLine(home))

	// Second brain: Git clones the bot pulls and pushes, or read-only copies.
	keep := []string{}
	for _, c := range plan.Brain {
		if !hermesProfileName.MatchString(strings.ToLower(c.ID)) {
			continue
		}
		keep = append(keep, c.ID)
		dest := `"$d/loom/brain/` + c.ID + `"`
		switch {
		case c.Error != "" && c.Remote == "":
			items = append(items, botSyncItem{Kind: "brain", Name: c.Label, Error: c.Error})
		default:
			it := botSyncItem{Kind: "brain", Name: c.Label}
			if c.Remote != "" {
				it.Detail = "git"
				dirty, ahead, err := h.gitCopy(ctx, pre, dest, c)
				it.Pending = dirty + ahead
				if err == nil {
					items = append(items, it)
					continue
				}
				if c.Archive == nil {
					it.Error = err.Error()
					items = append(items, it)
					continue
				}
				// A clone that holds the bot's writes is never replaced.
				if out, _ := h.run(ctx, pre+`[ -d `+dest+`/.git ] && echo clone`); strings.TrimSpace(out) == "clone" {
					it.Error = err.Error()
					items = append(items, it)
					continue
				}
				it.Note = err.Error()
			}
			it.Detail = "copy"
			tmp, err := h.upload(ctx, c.Archive)
			if err == nil {
				_, err = h.runFor(ctx, pre+`c=`+dest+`; [ -d "$c/.git" ] && { rm -f `+tmp+`; echo "a Git clone is there" >&2; exit 1; }; rm -rf "$c.new" && mkdir -p "$c.new" && base64 -d `+tmp+` | tar -xzf - -C "$c.new" && rm -rf "$c" && mv "$c.new" "$c"; r=$?; rm -f `+tmp+`; exit $r`, 120)
			}
			if err != nil {
				it.Error = err.Error()
			}
			items = append(items, it)
		}
	}
	// Copies of sources no longer chosen go, unless they hold writes not yet
	// sent back.
	if out, err := h.run(ctx, pre+`cd "$d/loom/brain" 2>/dev/null || exit 0; for c in */; do c=${c%/}; case " `+strings.Join(keep, " ")+` " in *" $c "*) continue;; esac; if [ -d "$c/.git" ] && [ -n "$(git -C "$c" status --porcelain; git -C "$c" log --oneline @{u}..HEAD 2>/dev/null)" ]; then printf 'K %s\n' "$c"; else rm -rf "$c"; fi; done`); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "K "); ok {
				items = append(items, botSyncItem{Kind: "brain", Name: name, Detail: "kept", Pending: 1})
			}
		}
	}

	// Skills: Loom's library under skills/loom/, with the guide.
	if plan.Skills == nil && len(plan.Brain) == 0 && len(plan.Connections) == 0 {
		if _, err := h.run(ctx, pre+`rm -rf "$d/skills/loom"`); err != nil {
			fail("skills", "skills", err)
		}
	} else {
		guide := botGuide(h.bot, plan, home)
		ok := true
		if plan.Skills != nil {
			tmp, err := h.upload(ctx, plan.Skills)
			if err == nil {
				_, err = h.run(ctx, pre+`s="$d/skills"; rm -rf "$s/.loom-new" && mkdir -p "$s/.loom-new" && base64 -d `+tmp+` | tar -xzf - -C "$s/.loom-new" && rm -rf "$s/loom" && mv "$s/.loom-new" "$s/loom"; r=$?; rm -f `+tmp+`; exit $r`)
			}
			if err != nil {
				ok = false
				fail("skills", "skills", err)
			} else {
				items = append(items, botSyncItem{Kind: "skills", Name: "skills", Detail: strconv.Itoa(plan.SkillCount)})
			}
		} else if _, err := h.run(ctx, pre+`s="$d/skills/loom"; mkdir -p "$s" && find "$s" -mindepth 1 -maxdepth 1 ! -name loom-offline -exec rm -rf {} +`); err != nil {
			ok = false
			fail("skills", "skills", err)
		}
		if ok {
			if err := h.writeFile(ctx, "skills/loom/loom-offline/SKILL.md", []byte(guide)); err != nil {
				fail("guide", "loom-offline", err)
			}
		}
	}

	// Connections, written in the profile's own MCP settings.
	if len(plan.Connections) > 0 || len(plan.Remove) > 0 {
		raw, err := h.readFile(ctx, "config.yaml")
		var data []byte
		if err == nil {
			data, err = setHermesConnections(raw, plan.Connections, plan.Remove)
		}
		if err == nil && !bytes.Equal(data, raw) {
			err = h.writeFile(ctx, "config.yaml", data)
		}
		names := make([]string, 0, len(plan.Connections))
		for n := range plan.Connections {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if err != nil {
				fail("connection", n, err)
			} else {
				items = append(items, botSyncItem{Kind: "connection", Name: n})
			}
		}
	}
	return items
}

// gitCopy clones the source on the bot's machine, or pulls it and pushes
// the commits the bot made; it returns the bot's uncommitted and unpushed
// changes.
func (h *hermesBot) gitCopy(ctx context.Context, pre, dest string, c botBrainCopy) (int, int, error) {
	branch := ""
	if c.Branch != "" {
		branch = ` --branch ` + shellQuote(c.Branch)
	}
	script := pre + `export GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND='ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new'; c=` + dest + `; ` +
		`if [ -d "$c/.git" ]; then git -C "$c" pull -q --ff-only 2>&1 || exit 3; [ "$(git -C "$c" rev-list --count @{u}..HEAD 2>/dev/null || echo 0)" -gt 0 ] && { git -C "$c" push -q 2>&1 || true; }; ` +
		`else rm -rf "$c.clone"; mkdir -p "$d/loom/brain" && git clone -q --depth 50` + branch + ` ` + shellQuote(c.Remote) + ` "$c.clone" 2>&1 || exit 4; rm -rf "$c" && mv "$c.clone" "$c"; fi; ` +
		`printf 'S %s %s\n' "$(git -C "$c" status --porcelain | wc -l)" "$(git -C "$c" rev-list --count @{u}..HEAD 2>/dev/null || echo 0)"`
	out, err := h.runFor(ctx, script, 300)
	var dirty, ahead int
	for _, line := range strings.Split(out, "\n") {
		if n, _ := fmt.Sscanf(line, "S %d %d", &dirty, &ahead); n == 2 {
			break
		}
	}
	if err != nil {
		return dirty, ahead, errors.New("Git (" + gitRemoteLabel(c.Remote) + "): " + gitFailure(out))
	}
	return dirty, ahead, nil
}

// gitFailure keeps the lines of Git's output that say why it failed.
func gitFailure(out string) string {
	var keep []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Please make sure") || strings.HasPrefix(line, "and the repository exists") {
			continue
		}
		keep = append(keep, strings.TrimPrefix(line, "fatal: "))
	}
	if len(keep) > 2 {
		keep = keep[len(keep)-2:]
	}
	if len(keep) == 0 {
		return "failed"
	}
	return strings.Join(keep, " · ")
}

// gitRemoteLabel shows a remote without what could be a credential.
func gitRemoteLabel(remote string) string {
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		return u.Host + u.Path
	}
	return remote
}

// --- personality ---

func (h *hermesBot) Soul(ctx context.Context) (string, error) {
	data, err := h.readFile(ctx, "SOUL.md")
	return string(data), err
}

func (h *hermesBot) SetSoul(ctx context.Context, text string) error {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return h.writeFile(ctx, "SOUL.md", []byte(text))
}
