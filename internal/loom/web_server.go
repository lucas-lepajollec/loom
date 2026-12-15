package loom

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/web"
)

const defaultWebPort = 2510

// cmdWeb starts the Loom v2 control hub HTTP server on the given port (default 2510).
func cmdWeb(args []string) error {
	if err := provisionDataDir(); err != nil {
		fmt.Printf("%s Loom data: %v\n", yellow("[!]"), err)
	}
	port := defaultWebPort
	if len(args) > 0 && args[0] != "" {
		n, err := strconv.Atoi(args[0])
		if err != nil {
			return fmt.Errorf("invalid port: %s", args[0])
		}
		port = n
	}
	host := webHost()
	if err := webListenCheck(host); err != nil {
		return err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not start Loom on %s: %w (stop the service using this port or choose another port with `loom web <port>`)", addr, err)
	}
	defer ln.Close()
	webBound.host, webBound.port = host, port
	tuneDefaultHTTPTransport()
	loadRememberedProviderKeys()

	lifecycleCtx, stopLifecycle := context.WithCancel(context.Background())
	defer stopLifecycle()
	go quotaHistoryLoop(lifecycleCtx)

	mux := newWebMux(lifecycleCtx)
	handler := web.WithCompression(mux)
	if err := webHTTPS.start(lifecycleCtx, handler, host); err != nil {
		fmt.Printf("[loom web] HTTPS unavailable: %v\n", err)
	}
	fmt.Printf("[loom web] http://%s  (Ctrl-C to stop)\n", addr)
	p, _, _ := readWebPassword()
	if p != nil {
		fmt.Printf("%s Browser access protected by a password and session cookie\n", green("[ok]"))
	} else if !webKeyConfigured() {
		fmt.Printf("%s control API is NOT protected (no key). Before exposing it to the internet:\n", yellow("[!]"))
		fmt.Printf("       %s\n", bold("loom password"))
	} else {
		fmt.Printf("%s API protected by a key (Authorization: Bearer …)\n", green("[ok]"))
	}

	srv := &http.Server{Handler: web.WithSecurityHeaders(handler, nil), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	return srv.Serve(ln)
}

func newWebMux(lifecycle ...context.Context) *http.ServeMux {
	migrateWebKeyToHash()

	mux := http.NewServeMux()
	var lifeCtx context.Context
	if len(lifecycle) > 0 {
		lifeCtx = lifecycle[0]
	}

	registerWebAssets(mux)
	registerWebLogin(mux)
	registerRetiredIntegrations(mux)
	api := webAPI(mux)

	// Core status, prefs, events, diagnostics, updates, startup, HTTPS, network
	api("/api/ping", handlePing)
	api("/api/status", handleStatus)
	api("/api/paths", handlePaths)
	api("/api/ram", handleRam)
	api("/api/prefs", handleWebPrefs)
	api("/api/events", handleDomainEvents)
	api("/api/https", handleHTTPS)
	api("/api/network/web", handleWebNetwork)
	api("/api/startup", handleStartup)
	api("/api/update", handleUpdateCheck)
	api("/api/update/apply", handleUpdateApply)
	api("/api/update/channel", handleUpdateChannel)
	api("/api/doctor", handleDoctor)
	api("/api/doctor/run", handleDoctorRun)
	api("/api/doctor/bundle", handleDoctorBundle)

	// Policy & Notifications
	api("/api/policy", handlePolicy)
	api("/api/policy/evaluate", handlePolicyEvaluate)
	api("/api/policy/audit", handlePolicyAudit)
	api("/api/policy/pending", handlePolicyPending)
	api("/api/workspace/sessions/{id}/requests/{request_id}", handleDiscussionRequest)
	registerNotifications(mux, api, lifeCtx)
	api("/api/push/key", handlePushKey)
	api("/api/push/subscribe", handlePushSubscribe)
	api("/api/push/unsubscribe", handlePushUnsubscribe)

	// Unified Sessions (Terminals) & Previews
	api("/api/terminals", handleTerminals)
	api("/api/terminals/close", handleTerminalClose)
	api("/api/terminals/ticket", handleTerminalTicket)
	mux.HandleFunc("/api/terminals/ws", handleTerminalWS)

	previews := newDevPreviewManager()
	previewCtx := lifeCtx
	if previewCtx == nil {
		previewCtx = context.Background()
	}
	if previewCtx.Done() != nil {
		go func() { <-previewCtx.Done(); previews.shutdown() }()
	}
	api("/api/previews", func(w http.ResponseWriter, r *http.Request) { previews.handle(previewCtx, w, r) })
	api("/api/previews/ports", previews.ports)
	api("/api/previews/document", handlePreviewDocument)
	api("/api/previews/reader", handlePreviewReader)

	// Files (Second Brain + Machine explorer)
	api("/api/files/root", handleFilesRoot)
	api("/api/files/tree", handleFilesTree)
	api("/api/files/read", handleFilesRead)
	api("/api/files/raw", handleFilesRaw)
	api("/api/files/write", handleFilesWrite)
	api("/api/files/op", handleFilesOp)
	api("/api/files/home", handleFilesHome)
	api("/api/files/list", handleFilesList)

	// Machines & Loom Nodes (lightweight: metrics, terminals, files, exec, SSH, probes, updates)
	api("/api/machines", handleRemoteMachines)
	api("/api/machines/pair", handleMachinesPair)
	api("/api/machines/discover", handleMachinesDiscover)
	api("/api/machines/delete", handleRemoteMachineDelete)
	api("/api/machines/folders", handleMachineFolders)
	api("/api/machines/local", handleLocalMachine)
	api("/api/machines/local/metrics", handleLocalMachineMetrics)
	api("/api/machines/{id}/metrics", handleMachineMetrics)
	api("/api/machines/metrics", handleMachinesMetrics)
	api("/api/machines/{id}/startup", handleMachineStartup)
	api("/api/machines/{id}/node/startup", handleMachineNodeStartup)
	api("/api/machines/{id}/node/migrate", handleMachineNodeMigrate)
	api("/api/machines/{id}/node", handleMachineNode)
	api("/api/machines/{id}/node/update", handleMachineNodeUpdate)
	api("/api/machines/{id}/node/modules", handleMachineNodeModules)
	api("/api/machines/{id}/node/update/apply", handleMachineNodeUpdate)
	api("/api/machines/{id}/node/update/ping", handleMachineNodeUpdate)
	api("/api/machines/roles", handleMachineRoles)
	api("/api/machines/ssh", handleMachinesSSH)
	api("/api/local-ai", handleLocalAI)
	api("/api/local-ai/config", handleLocalAIConfig)
	api("/api/agents/inventory", handleAgentsInventory)
	api("/api/node/info", handleNodeInfo)

	// Quotas (native CLIs + history) & Cloud Providers (vault + balances + agent sync)
	api("/api/quotas", handleQuotas)
	api("/api/quotas/accounts", handleQuotaAccounts)
	api("/api/quotas/reset", handleQuotaReset)
	api("/api/providers", handleProviders)
	api("/api/providers/save", handleProviderSave)
	api("/api/providers/models", handleProviderModels)
	api("/api/providers/disconnect", handleProviderDisconnect)
	api("/api/usage/providers", handleProviderBalances)
	api("/api/usage/providers/refresh", handleProviderBalanceRefresh)
	api("/api/cloud/sync/targets", handleCloudSyncTargets)
	api("/api/cloud/sync/apply", handleCloudSyncApply)

	// Connections: Skills & MCP (including T3 Code bidirectional sync)
	api("/api/skills/home", handleSkillsHome)
	api("/api/skills/sources", handleSkillSources)
	api("/api/capabilities/folder", handleCapabilitiesFolder)
	api("/api/capabilities/link", handleCapabilitiesLink)
	api("/api/capabilities/skill", handleCapabilitySkill)
	api("/api/capabilities/skill/edit", handleSkillEdit)
	api("/api/connections/history", handleConnHistory)
	api("/api/connections/logo", handleConnLogo)
	api("/api/mcp/t3", handleMCPT3Status)
	api("/api/mcp/t3/sync", handleMCPT3Sync)
	api("/api/mcp/server", handleMCPServerSettings)
	registerLoomMCPServer(mux)
	api("/api/mcp/portable", handleMCPPortable)
	api("/api/mcp/portable/import", handleMCPPortableImport)
	api("/api/mcp/file", handleMCPFile)
	api("/api/mcp/sources", handleMCPSources)
	api("/api/mcp/sources/adopt", handleMCPSourceAdopt)
	api("/api/mcp", handleMCP)
	api("/api/mcp/save", handleMCPSave)
	api("/api/mcp/delete", handleMCPDelete)
	api("/api/mcp/toggle", handleMCPToggle)
	api("/api/mcp/tool", handleMCPTool)
	api("/api/mcp/test", handleMCPTest)
	api("/api/mcp/registry/search", handleMCPRegistrySearch)

	return mux
}
