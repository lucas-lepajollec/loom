export const localCommands = ['/help', '/model', '/permissions', '/effort', '/terminal', '/stop'];
export function slashMatches(text, commands = localCommands) {
  if (!/^\/[^\s]*$/.test(text)) return [];
  return commands.filter(command => command.startsWith(text));
}

export function conversationRows(events) {
  const rows = [];
  const deltas = new Map();
  const pending = new Map();
  const tools = new Map();
  for (const event of events) {
    if (event.kind === 'resolved') {
      const row=pending.get(event.key);
      if(row)row.decision=event.text || '';
      pending.delete(event.key);
      continue;
    }
    if (event.kind === 'end' || event.kind === 'error' || event.kind === 'terminal' || event.kind === 'state' && ['starting','stopped','failed'].includes(event.key)) {
      pending.clear();
      deltas.clear();
      tools.clear();
    }
    if (event.kind === 'request') {
      const row={...event}; rows.push(row); pending.set(event.key,row); continue;
    }
    if ((event.kind === 'tool' || event.kind === 'tool_output') && event.key) {
      let row=tools.get(event.key);
      if(!row){row={kind:'tool',key:event.key,details:[],output:''};tools.set(event.key,row);rows.push(row);}
      if(event.title)row.title=event.title;
      if(event.status)row.status=event.status;
      if(event.kind==='tool_output') row.output+=event.text || '';
      else if(event.text && row.details.at(-1)!==event.text)row.details.push(event.text);
      continue;
    }
    if (event.kind === 'delta' || event.kind === 'replace') {
      let row = deltas.get(event.key);
      if (!row) {
        row = { kind: 'assistant', text: '' };
        deltas.set(event.key, row);
        rows.push(row);
      }
      row.text = event.kind === 'replace' ? event.text || '' : row.text + (event.text || '');
    } else rows.push(event);
  }
  return { rows, pending };
}
