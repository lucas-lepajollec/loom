package loom

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
)

const nodeAgentsPath = "/api/node/agents/native"

var nativeSessionPathID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func parseNativeSessionID(raw string) (string, bool) {
	if !nativeSessionPathID.MatchString(raw) {
		return "", false
	}
	p1, err1 := strconv.ParseUint(raw[0:8], 16, 32)
	p2, err2 := strconv.ParseUint(raw[9:13], 16, 16)
	p3, err3 := strconv.ParseUint(raw[14:18], 16, 16)
	p4, err4 := strconv.ParseUint(raw[19:23], 16, 16)
	p5, err5 := strconv.ParseUint(raw[24:36], 16, 48)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil {
		return "", false
	}
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", p1, p2, p3, p4, p5), true
}

// A paired node owns its own tmux server, data and CLI account. The main has
// access only through the saved node credential and the existing terminal grant.
func registerNativeNode(api func(string, http.HandlerFunc)) {
	gate := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !nodeTerminalEnabled() {
				nativeError(w, 409, nodeTerminalDisabled)
				return
			}
			h(w, r)
		}
	}
	api(nodeAgentsPath, gate(func(w http.ResponseWriter, r *http.Request) {
		if sid := r.Header.Get("X-Loom-Native-Session"); sid != "" {
			cleanID, ok := parseNativeSessionID(sid)
			if !ok {
				nativeError(w, 404, "unknown session")
				return
			}
			r2 := r.Clone(r.Context())
			r2.SetPathValue("id", cleanID)
			q := r2.URL.Query()
			if r.Header.Get("X-Loom-Native-Attach") == "1" {
				q.Set("attach", "1")
			}
			if r.Header.Get("X-Loom-Native-Metadata") == "1" {
				q.Set("metadata", "1")
			}
			if c := r.Header.Get("X-Loom-Native-Cursor"); c != "" {
				q.Set("cursor", c)
			}
			r2.URL.RawQuery = q.Encode()
			handleNativeSession(w, r2)
			return
		}
		handleNativeAgents(w, r)
	}))
	api(nodeAgentsPath+"/{id}", gate(handleNativeSession))
}
func nativeTargets() []map[string]string {
	list := []map[string]string{}
	for _, m := range loadRemoteMachines() {
		if usesNodeTerminal(m) {
			list = append(list, map[string]string{"id": m.ID, "name": m.Name})
		}
	}
	return list
}
func handleRemoteNative(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var method string
	switch r.Method {
	case http.MethodGet:
		method = http.MethodGet
	case http.MethodPost:
		method = http.MethodPost
	default:
		nativeError(w, 405, "method not allowed")
		return
	}
	machine, rawID := r.PathValue("machine"), r.PathValue("id")
	access, e := nodeMachineAccessForModule(machine, "terminal")
	if e != nil {
		nativeError(w, 409, e.Error())
		return
	}
	base, _, e := cleanNodeURL(access.URL)
	if e != nil {
		nativeError(w, 502, "invalid node address")
		return
	}
	id := ""
	if rawID != "" {
		cleanID, ok := parseNativeSessionID(rawID)
		if !ok {
			nativeError(w, 404, "unknown session")
			return
		}
		id = cleanID
	}
	attach := r.URL.Query().Get("attach") == "1"
	cursorText := ""
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		offset, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || offset < 0 {
			nativeError(w, 400, "invalid cursor")
			return
		}
		cursorText = strconv.FormatInt(offset, 10)
	}
	client := nodeControlClient(access.node)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	call := func(reqMethod string, metadata bool, b []byte) (*http.Response, error) {
		// The paired record exclusively selects the HTTP authority and path.
		// Session identity and journal cursor travel in headers so no request
		// input modifies the outbound URL.
		req, e := http.NewRequestWithContext(r.Context(), reqMethod, base+nodeAgentsPath, bytes.NewReader(b))
		if e != nil {
			return nil, e
		}
		if id != "" {
			req.Header.Set("X-Loom-Native-Session", id)
		}
		if metadata {
			req.Header.Set("X-Loom-Native-Metadata", "1")
		} else {
			if attach {
				req.Header.Set("X-Loom-Native-Attach", "1")
			}
			if cursorText != "" {
				req.Header.Set("X-Loom-Native-Cursor", cursorText)
			}
		}
		req.Header.Set("Authorization", "Bearer "+access.Token)
		req.Header.Set("Content-Type", "application/json")
		return client.Do(req)
	}
	var raw []byte
	if method == http.MethodPost {
		raw, e = io.ReadAll(http.MaxBytesReader(w, r.Body, 100<<10))
		if e != nil {
			nativeError(w, 413, "request too large")
			return
		}
		var s nativeagent.Session
		launch := id == ""
		if launch {
			if json.Unmarshal(raw, &s) != nil {
				nativeError(w, 400, "invalid session")
				return
			}
		} else {
			var a nativeagent.Action
			if json.Unmarshal(raw, &a) != nil || len(a.Files) > 0 {
				nativeError(w, 400, "invalid remote action")
				return
			}
			launch = a.Kind == "resume" || a.Kind == "terminal"
			if launch {
				resp, e := call(http.MethodGet, true, nil)
				if e != nil {
					nativeError(w, 502, "node unavailable")
					return
				}
				defer resp.Body.Close()
				if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&s) != nil || s.ID != id {
					nativeError(w, 409, "node session unavailable")
					return
				}
			}
		}
		if launch && !nativePolicyFor(w, r, s, machine) {
			return
		}
	}
	resp, e := call(method, false, raw)
	if e != nil {
		nativeError(w, 502, "node unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 && id == "" {
		nativeError(w, 409, "update this Loom node to use native agents")
		return
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		nativeError(w, 502, "unexpected node redirect")
		return
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		nativeError(w, 502, fmt.Sprintf("node HTTP %d", resp.StatusCode))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 16<<20))
}
