// Drives the window through WebDriver, one action per run:
//   start | stop | see TEXT | gone TEXT | click NAME | on NAME | type FIELD VALUE | choose LABEL OPTION
import { readFileSync, writeFileSync } from 'node:fs';
import { setTimeout as sleep } from 'node:timers/promises';

const [action, a, b] = process.argv.slice(2);
const FILE = '/tmp/session';
const wd = async (method, path, body) => {
  const res = await fetch(`http://127.0.0.1:4444${path}`, {
    method, body: body && JSON.stringify(body), headers: { 'content-type': 'application/json' },
  });
  const { value } = await res.json();
  if (!res.ok) throw new Error(`${value.error}: ${value.message}`);
  return value;
};
const session = () => `/session/${readFileSync(FILE, 'utf8')}`;
const run = (script, ...args) => wd('POST', `${session()}/execute/sync`, { script, args });
const text = () => run('return document.body.innerText');
const until = async (what, check) => {
  for (let i = 0; i < 80; i++) {
    const found = await check();
    if (found) return found;
    await sleep(250);
  }
  throw new Error(`no ${what}; the window shows:\n${await text()}`);
};
// What a person would call the element: its label or its text.
const find = (name) => until(name, () => run(`
  const name = arguments[0];
  const all = [...document.querySelectorAll('button, input, select, summary')].filter((e) => !e.disabled && e.checkVisibility());
  const called = (e) => [e.getAttribute('aria-label'), e.innerText?.trim(), e.closest('label')?.innerText?.trim().split('\\n')[0]];
  return all.find((e) => called(e).includes(name)) ?? all.find((e) => e.innerText?.includes(name)) ?? null`, name));
const id = (element) => Object.values(element)[0];

switch (action) {
  case 'start': {
    const s = await wd('POST', '/session', { capabilities: { alwaysMatch: { 'tauri:options': { application: '/usr/bin/sitka-desktop' } } } });
    writeFileSync(FILE, s.sessionId);
    break;
  }
  case 'stop': await wd('DELETE', session()); break;
  case 'see': await until(a, async () => (await text()).includes(a)); break;
  case 'gone': await until(`end of ${a}`, async () => !(await text()).includes(a)); break;
  case 'click': await wd('POST', `${session()}/element/${id(await find(a))}/click`, {}); break;
  case 'on': await until(`${a} turned on`, async () => run('return arguments[0].checked', await find(a))); break;
  case 'type': await wd('POST', `${session()}/element/${id(await find(a))}/value`, { text: b }); break;
  case 'choose': {
    const option = await run('return [...arguments[0].options].find((o) => o.text === arguments[1])', await find(a), b);
    await wd('POST', `${session()}/element/${id(option)}/click`, {});
    break;
  }
  default: throw new Error(`unknown action ${action}`);
}
