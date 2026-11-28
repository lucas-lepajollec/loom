package loom

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Outils MCP pour que les agents gèrent skills, logos et retours en arrière.
// Toute écriture attend l'accord du propriétaire dans Loom ; l'état
// précédent reste restaurable une semaine.

const (
	skillEditTool    = "loom_skill_edit"
	connHistoryTool  = "loom_connections_history"
	connRestoreTool  = "loom_connections_restore"
	connLogoToolName = "loom_connection_logo"
)

func isConnectionWriteTool(name string) bool {
	return name == skillEditTool || name == connRestoreTool || name == connLogoToolName
}

func decodeStrict(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func confirmConnectionChange(ctx context.Context, subject, detail string) error {
	mgr, session := policyTurn(ctx)
	in := sessionPolicyInput(session, subject, policy.Confirm)
	in.Detail = detail
	return authorizeMCPPolicy(ctx, mgr, in, true)
}

func registerConnectionTools(s *mcp.Server) {
	s.AddTool(&mcp.Tool{Name: skillEditTool, Description: "Create, rewrite or delete a skill in the user's capabilities folder, after owner approval. action create takes name (lowercase-dashes), description and body; save takes name and raw (the complete SKILL.md with name and description front matter); delete takes name. The previous version stays restorable for a week.",
		InputSchema: mcpObjectSchema([]string{"action", "name"}, map[string]string{"action": "string", "name": "string", "description": "string", "body": "string", "raw": "string"})},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var e skillEdit
			if decodeStrict(req.Params.Arguments, &e) != nil {
				return nil, errors.New("invalid skill edit")
			}
			e.Expect = ""
			switch e.Action {
			case "create":
				if err := checkSkillMarkdown(newSkillMarkdown(e.Name, e.Description, e.Body)); err != nil {
					return nil, err
				}
			case "save":
				if err := checkSkillMarkdown(e.Raw); err != nil {
					return nil, err
				}
			case "delete":
			default:
				return nil, errors.New("action is create, save or delete")
			}
			if _, _, err := findFolderSkill(e.Name); err != nil && e.Action != "create" {
				return nil, err
			}
			size := len(e.Raw) + len(e.Body)
			if err := confirmConnectionChange(ctx, skillsManageSubject, fmt.Sprintf("%s skill %q (%d bytes of instructions)", e.Action, e.Name, size)); err != nil {
				return nil, err
			}
			name, err := applySkillEdit(e, "agent")
			if err != nil {
				return nil, err
			}
			return mcpJSONResult(map[string]any{"name": name, "action": e.Action, "restorable_for_hours": int(connHistoryKeep.Hours())})
		})
	s.AddTool(&mcp.Tool{Name: connHistoryTool, Description: "List skill and MCP server changes that can still be restored (deleted or replaced versions, kept for a week).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcpJSONResult(map[string]any{"history": listConnRevisions()})
		})
	s.AddTool(&mcp.Tool{Name: connRestoreTool, Description: "Restore a skill or MCP server version listed by loom_connections_history, after owner approval. The current version stays restorable.",
		InputSchema: mcpObjectSchema([]string{"id"}, map[string]string{"id": "string"})},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct {
				ID string `json:"id"`
			}
			if decodeStrict(req.Params.Arguments, &a) != nil || a.ID == "" {
				return nil, errors.New("invalid restore request")
			}
			var target *connRevisionView
			for _, r := range listConnRevisions() {
				if r.ID == a.ID {
					target = &r
					break
				}
			}
			if target == nil {
				return nil, errors.New("this change can no longer be restored")
			}
			if err := confirmConnectionChange(ctx, connManageSubject, fmt.Sprintf("restore %s %q as it was before it was %s", target.Kind, target.Name, target.Action)); err != nil {
				return nil, err
			}
			r, err := restoreConnRevision(a.ID, "agent")
			if err != nil {
				return nil, err
			}
			return mcpJSONResult(map[string]any{"restored": r.Kind, "name": r.Name})
		})
	s.AddTool(&mcp.Tool{Name: connLogoToolName, Description: "Set or remove the logo Loom shows for an MCP server, a skill or an engine, after owner approval. kind is mcp, skill or engine. Give image_base64 (PNG, JPEG, WebP, GIF or SVG up to 256 KB), or path to an image file on the Loom machine; give neither to remove the logo.",
		InputSchema: mcpObjectSchema([]string{"kind", "name"}, map[string]string{"kind": "string", "name": "string", "image_base64": "string", "path": "string"})},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct {
				Kind  string `json:"kind"`
				Name  string `json:"name"`
				Image string `json:"image_base64"`
				Path  string `json:"path"`
			}
			if decodeStrict(req.Params.Arguments, &a) != nil {
				return nil, errors.New("invalid logo request")
			}
			key := a.Kind + ":" + a.Name
			if !connLogoKeyRe.MatchString(key) {
				return nil, errors.New("kind is mcp, skill or engine, with the item's name")
			}
			var data []byte
			var err error
			switch {
			case a.Path != "":
				if !filepath.IsAbs(a.Path) {
					return nil, errors.New("path must be absolute")
				}
				info, statErr := os.Stat(a.Path)
				if statErr != nil || !info.Mode().IsRegular() || info.Size() > connLogoMax {
					return nil, errors.New("path must be an image file up to 256 KB")
				}
				data, err = os.ReadFile(a.Path)
			case a.Image != "":
				data, err = base64.StdEncoding.DecodeString(a.Image)
			}
			if err != nil {
				return nil, errors.New("unreadable image")
			}
			if len(data) > 0 {
				if _, err := detectLogoType(data); err != nil {
					return nil, err
				}
			}
			action := "set"
			if len(data) == 0 {
				action = "remove"
			}
			if err := confirmConnectionChange(ctx, connManageSubject, fmt.Sprintf("%s the logo of %s %q (%d bytes)", action, a.Kind, a.Name, len(data))); err != nil {
				return nil, err
			}
			if err := setConnLogo(key, data); err != nil {
				return nil, err
			}
			return mcpJSONResult(map[string]any{"key": key, "action": action})
		})
}
