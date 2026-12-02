import { nativeSessions } from '../features/agents/native-store.js';
import { t } from '../core/i18n.js';
import { html, useEffect, useRef, useStore, cls } from '../core/lib.js';
import { Icon } from '../ui/icons.js';
import { usePhone } from '../core/viewport.js';
import { agents, projectOf, recentCompletionMs, refreshAll, refreshConnection, restorable, stateOf } from '../features/agents/store.js';
import { ApprovalTray } from '../features/agents/approvals.js';
import { lt } from '../features/agents/labels.js';
import { RestoreBanner } from '../features/agents/control.js';
import { CliMark } from '../features/agents/new-session.js';
import { openSession } from '../features/agents/nav.js';
import { ago } from '../features/agents/rail.js';
import { usePullRefresh } from './touch.js';
import { BurgerButton } from './phone-nav.js';
import { loomApprovals, LoomApproval, refreshLoomApprovals } from './approvals.js';

export function inboxItems(st) {
  const approvals = [...st.approvals, ...(st.policy || [])].filter(a => a.id && a.sessionId && a.kind !== 'idle');
  const blocked = new Set(approvals.map(a => a.sessionId));
  const replies = new Map();
  for (const a of st.approvals) {
    if (a.id && a.kind === 'idle' && a.sessionId && !blocked.has(a.sessionId) &&
        (!replies.has(a.sessionId) || a.createdAt > replies.get(a.sessionId).createdAt)) replies.set(a.sessionId, a);
  }
  return { approvals: approvals.sort((a, b) => (a.createdAt || 0) - (b.createdAt || 0)), replies: [...replies.values()] };
}

export async function refreshAgentInbox() {
  if (await refreshConnection() === 'ready') await refreshAll();
}

function SessionLink({ session, sessionId, fallback, status, at, summary, current }) {
  return html`<button type="button" class="attention-session" data-current=${current ? '' : undefined}
      onClick=${() => openSession(sessionId, 'chat')}>
    ${session ? html`<${CliMark} mode=${session.mode} size="xs" />` : html`<${Icon} n="agent" />`}
    <span class="attention-session-text">
      <b>${session?.name || fallback || sessionId.slice(0, 8)}</b>
      ${(status || session?.workingDir || at) && html`<small>${[status, session?.workingDir && projectOf(session.workingDir), at && ago(at)].filter(Boolean).join(' · ')}</small>`}
      ${summary && html`<span class="inbox-row-text">${summary}</span>`}
    </span>
    <${Icon} n="right" />
  </button>`;
}

function Column({ title, icon, count, empty, children, urgent }) {
  return html`<section class=${cls('attention-lane', urgent && 'urgent')} aria-label=${title}>
    <header><${Icon} n=${icon} /><h2>${title}</h2><span class="attention-count">${count}</span></header>
    ${count ? children : html`<p class="attention-empty">${empty}</p>`}
  </section>`;
}

export function AttentionBoard({ requestId = '', mobileEntry = false }) {
  const st = useStore(agents, s => ({
    approvals: s.approvals, policy: s.policy, sessions: s.sessions, order: s.order,
    completed: s.completed, seen: s.seen, restore: s.restore, conn: s.conn, loaded: s.loaded,
  }));
  const native = useStore(nativeSessions,s=>s.rows);
  const nativeRequests=native.filter(s=>!s.offline && s.pending);
  const nativeWorking=native.filter(s=>!s.offline && s.state==='working'&&!s.pending);
  const { approvals, replies } = inboxItems(st);
  const { items: external, discussions } = useStore(loomApprovals);
  const blocked = new Set(approvals.map(a => a.sessionId));
  const working = st.order.map(id => st.sessions[id]).filter(s => s && !blocked.has(s.id) && ['working', 'starting'].includes(stateOf(s)))
    .sort((a, b) => (b.lastActivityAt || b.createdAt || 0) - (a.lastActivityAt || a.createdAt || 0));
  const needsReply = new Set([...approvals, ...replies].map(a => a.sessionId));
  const completed = Object.entries(st.completed).filter(([id, at]) => st.sessions[id] && !needsReply.has(id)
    && Date.now() - at < recentCompletionMs && ['idle', 'stopped'].includes(stateOf(st.sessions[id])))
    .sort(([, a], [, b]) => b - a);
  const restore = restorable(st);
  const ready = st.conn.state === 'ready';
  const list = useRef();
  const pull = usePullRefresh(() => Promise.allSettled([refreshAgentInbox(), refreshLoomApprovals()]));
  const currentRequest = approvals.some(a => a.id === requestId) || replies.some(a => a.id === requestId)
    || [...external, ...discussions].some(a => a.request_id === requestId);
  useEffect(() => {
    if (!currentRequest) return;
    const target = list.current?.querySelector('[data-current]');
    target?.scrollIntoView({ block: 'nearest' });
    const link = target?.matches('a,button') ? target : target?.querySelector('a,button');
    link?.focus({ preventScroll: true });
  }, [requestId, currentRequest]);
  const requestCount = nativeRequests.reduce((n,s)=>n+s.pending,0) + approvals.length + external.length + discussions.length;
  const loading = st.conn.state === 'idle' || st.conn.state === 'connecting' || ready && !st.loaded;
  return html`<div class="cm-scroll attention-scroll" ref=${list} ...${pull}>
    <div class="attention-board">
      ${!mobileEntry && html`<header class="attention-heading"><h1>${t('mobile.inbox')}</h1></header>`}
      ${loading && html`<p class="attention-status" role="status"><span class="spinner"></span>${t('agents.conn.connecting')}</p>`}
      ${!loading && !ready && html`<a class="attention-status" href="#/agents/overview"><${Icon} n="alert" /><span>${t('mobile.inbox_unavailable')}</span><${Icon} n="right" /></a>`}
      <div class="attention-grid">
        <${Column} icon="lock" title=${t('agents.attention.requests')} count=${requestCount} empty=${t('agents.attention.no_requests')} urgent=${requestCount > 0}>
          ${nativeRequests.map(row=>html`<a class="attention-session attention-card" href=${'#/agents/native/'+row.id}>${row.provider} · ${t('native.request')} (${row.pending})</a>`)}
          ${approvals.map(item => {
            const session = st.sessions[item.sessionId];
            const kind = item.kind === 'question' ? 'question' : 'approval';
            const current = item.id === requestId;
            return html`<article class="attention-card" key=${item.id} data-current=${current ? '' : undefined}>
              ${session ? html`<${SessionLink} session=${session} sessionId=${item.sessionId} at=${item.createdAt} status=${lt('state', kind)} />`
                : html`<p class="attention-orphan"><${Icon} n="agent" />${item.sessionName || t('agents.attention.missing_session')}${item.createdAt && ' · ' + ago(item.createdAt)}</p>`}
              <${ApprovalTray} item=${item} session=${session} onTerminal=${session ? () => openSession(item.sessionId, 'term') : undefined} />
            </article>`;
          })}
          ${discussions.map(item => html`<a key=${item.request_id} class="attention-session attention-card" href=${'#/chat/' + encodeURIComponent(item.session_id)}
                data-current=${item.request_id === requestId ? '' : undefined}>
            <${Icon} n="chat" /><span class="attention-session-text"><b>${item.discussion_title || t('app.palette.nouvelle_discussion')}</b>
              <small>${lt('state', item.subject === 'approval' ? 'approval' : 'question')}</small></span><${Icon} n="right" /></a>`)}
          ${external.map(item => html`<article key=${item.request_id} class="attention-card" data-current=${item.request_id === requestId ? '' : undefined}>
            <${LoomApproval} item=${item} /></article>`)}
        </${Column}>
        <${Column} icon="play" title=${t('agents.attention.working')} count=${working.length+nativeWorking.length} empty=${t('agents.attention.no_working')}>
          ${nativeWorking.map(row=>html`<a class="attention-session" href=${'#/agents/native/'+row.id}>${row.provider} · ${row.dir}</a>`)}
          ${working.map(s => html`<${SessionLink} key=${s.id} session=${s} sessionId=${s.id} status=${lt('state', stateOf(s))} at=${s.lastActivityAt || s.createdAt} />`)}
        </${Column}>
        <${Column} icon="inbox" title=${t('agents.attention.review')} count=${replies.length + completed.length} empty=${t('agents.attention.no_review')}>
          ${replies.map(item => html`<${SessionLink} key=${item.id} session=${st.sessions[item.sessionId]} sessionId=${item.sessionId}
            current=${item.id === requestId} status=${t('agents.state.reply')} at=${item.createdAt} fallback=${item.sessionName} summary=${item.toolSummary || item.message} />`)}
          ${completed.map(([id, at]) => html`<${SessionLink} key=${id} session=${st.sessions[id]} sessionId=${id} at=${at}
            status=${at > (st.seen[id] || 0) ? lt('state', 'unseen') : t('agents.attention.completed')} />`)}
        </${Column}>
      </div>
      ${ready && restore.length > 0 && html`<${RestoreBanner} />`}
    </div>
  </div>`;
}

export function InboxPage({ route }) {
  const phone = usePhone();
  return html`<div class=${cls('view attention-page', phone && 'phone-page')}>
    ${phone && html`<header class="phone-title"><${BurgerButton} /><h1>${t('mobile.inbox')}</h1></header>`}
    <${AttentionBoard} requestId=${route.sub} mobileEntry=${phone} />
  </div>`;
}
