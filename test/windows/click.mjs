// Clicks a button in the window of the app: node click.mjs PORT TEXT. WebView2 has to
// run with --remote-debugging-port=PORT.
const [port, text] = process.argv.slice(2);
const sleep = (ms) => new Promise((done) => { setTimeout(done, ms); });
const code = `(() => {
  const button = [...document.querySelectorAll('button')].find((b) => b.textContent === ${JSON.stringify(text)});
  button?.click();
  return button ? 'clicked' : document.body.innerText;
})()`;
let seen = 'nothing';
for (let i = 0; i < 40; i++, await sleep(1000)) {
  try {
    const pages = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
    const socket = new WebSocket(pages.find((p) => p.type === 'page').webSocketDebuggerUrl);
    await new Promise((done, fail) => { socket.onopen = done; socket.onerror = fail; });
    socket.send(JSON.stringify({ id: 1, method: 'Runtime.evaluate', params: { expression: code } }));
    const answer = await new Promise((done, fail) => {
      socket.onmessage = (m) => done(JSON.parse(m.data));
      socket.onclose = () => fail(new Error('the window has closed'));
    });
    socket.close();
    seen = answer.result.result.value;
    if (seen === 'clicked') process.exit(0);
  } catch (e) { seen = String(e); }
}
console.error(`no button "${text}": ${seen}`);
process.exit(1);
