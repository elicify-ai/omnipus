// Loopback stand-in for the unused shared shard gateway's onboarding probe only.
// Real test turns still use the pinned spec's own provider fixture.
const http = require('node:http');
const model = process.argv[2];
const server = http.createServer((req, res) => {
  const send = (status, data) => {
    res.writeHead(status, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(data));
  };
  if (req.method === 'GET' && /^\/(?:v1\/)?models$/.test(req.url)) {
    return send(200, { object: 'list', data: [{ id: model, object: 'model' }] });
  }
  if (req.method === 'POST' && /^\/(?:v1\/)?chat\/completions$/.test(req.url)) {
    let body = '';
    req.setEncoding('utf8');
    req.on('data', chunk => body += chunk);
    req.on('end', () => {
      let input;
      try { input = JSON.parse(body); } catch { return send(400, { error: 'invalid JSON' }); }
      if (input.stream) return send(400, { error: 'shared gateway is for setup only' });
      send(200, {
        id: '1125-setup-probe', model, object: 'chat.completion',
        choices: [{ index: 0, message: { role: 'assistant', content: 'ok' }, finish_reason: 'stop' }],
        usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
      });
    });
    return;
  }
  send(404, { error: 'unexpected shared provider route' });
});
server.listen(0, '127.0.0.1', () => console.log(`http://127.0.0.1:${server.address().port}/v1`));
