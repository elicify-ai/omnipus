import http from 'node:http';
import { once } from 'node:events';
import fs from 'node:fs';

// The synthetic fixture must post inside its own preview prefix: the real
// preview CSP forbids sending to a separate local collector origin. Forward
// every other request, including WebSocket upgrades, to the actual gateway.
export async function startFixtureProxy(upstreamPort, listenPort, receipt) {
  const fd = fs.openSync(receipt, 'wx', 0o600);
  const save = row => {
    const line = JSON.stringify(row) + '\n';
    fs.writeSync(fd, line);
  };
  const sockets = new Set();
  const track = socket => {
    sockets.add(socket);
    socket.once('close', () => sockets.delete(socket));
  };
  const sourceRoute = /^\/preview\/[A-Za-z0-9_%.-]+\/[A-Za-z0-9_%.-]+\/(?:e2e-live-probe-\d+\/)?lv-sample\.json$/;
  const sourceId = /^e2e-live-probe-\d+\/(a|b-\d+)$/;
  const validHz = hz => Number.isSafeInteger(hz) && hz >= 350 && hz <= 2000;
  const tuneFile = receipt.replace(/source\.jsonl$/, 'tune.jsonl');
  const proxy = http.createServer(async (req, res) => {
    if (req.method === 'POST' && sourceRoute.test(req.url)) {
      try {
        let body = '';
        for await (const part of req) {
          body += part;
          if (body.length > 2000) throw new Error('oversize source sample');
        }
        const data = JSON.parse(body);
        if (data.pointerProbe === true) {
          const {fixture,epochMs,kind,sequence,xRatio,trusted} = data;
          if (!sourceId.test(fixture) || !Number.isFinite(epochMs) || !Number.isSafeInteger(sequence) ||
            !['ready','pointerdown','pointerup'].includes(kind) || !(xRatio === null || Number.isFinite(xRatio)) || typeof trusted !== 'boolean') {
            throw Error('invalid pointer receipt');
          }
          save({station:'click-source',fixture,epochMs,receivedMs:Date.now(),kind,sequence,xRatio,trusted});
          res.writeHead(204).end();
          return;
        }
        const { fixture, epochMs, currentTime, state, rms, visibility, gain, hz, sequence, actualHz } = data;
        if (!sourceId.test(fixture) || !Number.isFinite(epochMs) || !validHz(hz) ||
            !Number.isSafeInteger(sequence) || !['none', 'running', 'suspended', 'interrupted', 'closed'].includes(state) ||
            !['visible', 'hidden', 'prerender'].includes(visibility) ||
            ![currentTime, rms, gain, actualHz].every(x => x === null || Number.isFinite(x))) {
          throw new Error('invalid source sample');
        }
        save({ station: 'source', fixture, epochMs, currentTime, state, rms, visibility, gain, hz, sequence, actualHz });
        const tune = fs.existsSync(tuneFile) ? fs.readFileSync(tuneFile,'utf8').trim().split('\n').filter(Boolean)
          .map(row => JSON.parse(row)).findLast(row => row.fixture === fixture) : undefined;
        res.writeHead(200, {'Content-Type':'application/json', 'Cache-Control':'no-store'})
          .end(JSON.stringify({hz:validHz(tune?.hz) ? tune.hz : null, serial:tune?.serial ?? 0}));
      } catch (error) {
        save({ station: 'source-error', epochMs: Date.now(), error: String(error.message) });
        res.writeHead(400).end();
      }
      return;
    }
    const link = http.request({ hostname: '127.0.0.1', port: upstreamPort,
      method: req.method, path: req.url, headers: req.headers }, incoming => {
      res.writeHead(incoming.statusCode, incoming.headers);
      incoming.pipe(res);
    });
    link.on('error', () => { if (!res.headersSent) res.writeHead(502); res.end(); });
    res.on('close', () => { if (!res.writableFinished) link.destroy(); });
    req.pipe(link);
  });
  proxy.on('connection', track);
  proxy.on('upgrade', (req, client, head) => {
    const link = http.request({ hostname: '127.0.0.1', port: upstreamPort,
      method: req.method, path: req.url, headers: req.headers });
    link.on('error', () => client.destroy());
    client.on('close', () => link.destroy());
    link.on('response', response => { response.resume(); client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n'); });
    link.on('upgrade', (response, upstream, initial) => {
      track(upstream);
      const headers = response.rawHeaders.reduce((out, key, i, all) => i % 2 ? out : `${out}${key}: ${all[i + 1]}\r\n`, '');
      client.write(`HTTP/1.1 ${response.statusCode} ${response.statusMessage}\r\n${headers}\r\n`);
      if (initial.length) client.write(initial);
      if (head.length) upstream.write(head);
      client.on('error', () => upstream.destroy());
      upstream.on('error', () => client.destroy());
      client.pipe(upstream).pipe(client);
    });
    link.end();
  });
  proxy.listen(listenPort, '127.0.0.1');
  await once(proxy, 'listening');
  return async () => {
    const closed = once(proxy, 'close');
    proxy.close();
    for (const socket of sockets) socket.destroy();
    await closed;
    fs.closeSync(fd);
  };
}
