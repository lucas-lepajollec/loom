import test from 'node:test';
import assert from 'node:assert/strict';
import { conversationRows, localCommands, slashMatches } from '../next/js/features/agents/native-events.js';

test('local slash palette filters model, effort and permissions without CLI input', () => {
  assert.deepEqual(slashMatches('/'), localCommands);
  assert.deepEqual(slashMatches('/mo'), ['/model']);
  assert.deepEqual(slashMatches('inside /mo'), []);
  assert.deepEqual(slashMatches('/model foo'), []);
});

test('one assistant row per streamed item and terminal invalidates old decisions', () => {
  const events = [
    {kind:'delta',key:'one',text:'ab'}, {kind:'tool',text:'call'},
    {kind:'delta',key:'one',text:'c'}, {kind:'request',key:'r1'},
    {kind:'resolved',key:'r1'}, {kind:'request',key:'r2'}, {kind:'terminal'},
    {kind:'delta',key:'one',text:'new'}, {kind:'request',key:'r3'},
  ];
  const {rows,pending}=conversationRows(events);
  assert.deepEqual(rows.filter(e=>e.kind==='assistant').map(e=>e.text), ['abc','new']);
  assert.deepEqual([...pending.keys()], ['r3']);
  assert.equal(events[0].text,'ab');
});

test('tool updates keep their command, output and final state on one card', () => {
  const events=[{kind:'tool',key:'42',title:'Read',status:'running',text:'a.md'},
    {kind:'tool_output',key:'42',text:'hello'}, {kind:'tool',key:'42',status:'completed',text:'done'}];
  const {rows}=conversationRows(events);
  assert.equal(rows.length,1);
  assert.deepEqual(rows[0],{kind:'tool',key:'42',title:'Read',status:'completed',details:['a.md','done'],output:'hello'});
  assert.equal(events[0].status,'running');
});
