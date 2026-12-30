package captureext

import (
	"strconv"
	"testing"
)

func TestEncoderTabCaptureRetry(t *testing.T) {
	for _, scenario := range []string{"recovers", "retry-fails", "not-allowed", "other-abort", "superseded", "socket-closed", "superseded-and-closed"} {
		t.Run(scenario, func(t *testing.T) {
			runEncoderReliabilityJS(t, "const scenario="+strconv.Quote(scenario)+";"+encoderCaptureRetryJS)
		})
	}
}

const encoderCaptureRetryJS = `
(async () => {
  // Drive timers without waiting on the host clock or replacing the capture loop.
  let now = 0, nextTimer = 0;
  const timers = new Map();
  const flush = () => new Promise(resolve => setImmediate(resolve));
  sandbox.setTimeout = (fn, delay) => {
    timers.set(++nextTimer, {fn, at: now + delay});
    return nextTimer;
  };
  sandbox.clearTimeout = id => timers.delete(id);
  sandbox.setInterval = () => ++nextTimer;
  sandbox.clearInterval = () => {};
  async function advance(to) {
    for (;;) {
      const next = [...timers].filter(([, t]) => t.at <= to).sort((a, b) => a[1].at - b[1].at)[0];
      if (!next) break;
      const [id, timer] = next;
      now = timer.at;
      timers.delete(id);
      timer.fn();
      await flush();
    }
    now = to;
  }

  const sockets = [], ids = [], recordings = [], offers = [], statuses = [];
  const state = sandbox.window.__omnipusState;
  let status = state.status;
  Object.defineProperty(state, 'status', {get: () => status, set: next => {
    status = next;
    statuses.push(next);
  }});
  sandbox.WebSocket = class {
    static OPEN = 1;
    constructor() {
      this.index = sockets.length;
      this.readyState = 0;
      this.events = {};
      this.closeCalls = 0;
      sockets.push(this);
    }
    addEventListener(name, fn) { this.events[name] = fn; }
    open() { this.readyState = 1; return this.events.open(); }
    disconnect() { this.readyState = 3; this.events.close(); }
    close() { this.closeCalls++; this.disconnect(); }
    send(raw) {
      const frame = JSON.parse(raw);
      if (frame.type === 'browser_capture_offer') offers.push({socket: this.index, at: now, frame});
    }
  };
  sandbox.chrome.debugger = {getTargets: async () => [
    {id: 'fixture', type: 'page', tabId: 7}, {id: 'replacement', type: 'page', tabId: 99},
  ]};
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => {
    const id = 'source-' + targetTabId + '-' + (ids.length + 1);
    ids.push({tab: targetTabId, id, at: now});
    return id;
  }};
  const shutdownAbort = () => new DOMException('Failed due to shutdown', 'AbortError');
  const firstError = scenario === 'not-allowed' ? new DOMException('Failed due to shutdown', 'NotAllowedError')
    : scenario === 'other-abort' ? new DOMException('The device was interrupted', 'AbortError') : shutdownAbort();
  let mediaCalls = 0;
  sandbox.navigator = {mediaDevices: {getUserMedia: async c => {
    mediaCalls++;
    if (mediaCalls === 1) throw firstError;
    if (mediaCalls === 2 && scenario === 'retry-fails') throw shutdownAbort();
    recordings.push(c.video.mandatory.chromeMediaSourceId);
    const track = {kind: 'video', readyState: 'live', stop() {}, getSettings: () => ({width: 888, height: 456})};
    return {getTracks: () => [track], getVideoTracks: () => [track], getAudioTracks: () => []};
  }}};
  sandbox.RTCPeerConnection = class {
    constructor() { this.iceGatheringState = 'complete'; this.senders = []; }
    addTrack(track) { this.senders.push({track, getParameters: () => ({encodings: []}), setParameters: async () => {}}); }
    getSenders() { return this.senders; }
    getTransceivers() { return []; }
    async createOffer() { return {sdp: 'v=0\r\n'}; }
    async setLocalDescription(o) { this.localDescription = o; }
    close() {}
  };

  const offer = (socket, at, generation, target) => ({socket, at, frame: {
    type: 'browser_capture_offer', sdp: 'v=0\r\n', capture_generation: generation, target_id: target, offer_id: 1,
  }});
  const errorRecords = error => Array.from(state.history, item => item.evt).filter(line => line.includes(String(error)));
  const assertFailure = error => {
    assert.equal(state.lastError, String(error), 'lastError contains the terminal capture failure');
    assert.equal(statuses.filter(s => s === 'error').length, 1, 'one terminal error status');
    assert.equal(status, 'reconnecting', 'closing the failed socket schedules reconnect');
    assert.equal(sockets[0].closeCalls, 1, 'the encoder closes the failed socket once');
    assert.equal(state.reconnectAttempts, 1, 'one reconnect scheduled');
    assert.deepEqual(offers, [], 'no offer on the failed socket');
  };
  async function assertReconnect(at, streamID, generation = 1, target = 'fixture') {
    await advance(at - 1);
    assert.equal(sockets.length, 1, 'no new connection before the normal 1000 ms backoff');
    await advance(at);
    assert.equal(sockets.length, 2, 'one new connection after the normal backoff');
    await sockets[1].open();
    assert.deepEqual(recordings, [streamID], 'a fresh capture succeeds after reconnect');
    assert.deepEqual(offers, [offer(1, at, generation, target)], 'only the new socket carries an offer');
  }

  run('connectOnce(readConfig())');
  const first = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt requests one stream ID');
  assert.deepEqual(recordings, [], 'the initial getUserMedia call rejects');

  if (scenario === 'not-allowed' || scenario === 'other-abort') {
    assertFailure(firstError);
    assert.equal(errorRecords(firstError).length, 1, 'a nonmatching error is recorded once');
    await assertReconnect(1000, 'source-7-2');
    assert.deepEqual(ids.map(i => i.at), [0, 1000], 'no local retry for a nonmatching error');
    return;
  }

  assert.equal(sockets[0].closeCalls, 0, 'the first shutdown AbortError must keep the original socket open');
  assert.equal(status, 'capturing', 'the retry wait does not enter error status');
  assert.equal(state.lastError, null, 'a pending retry does not publish a terminal error');
  assert.equal(errorRecords(firstError).length, 1, 'record the first error on its own line');
  assert.match(errorRecords(firstError)[0], /retrying once/i, 'the first failure announces one retry');
  await advance(50);
  const superseded = scenario.startsWith('superseded');
  const disconnected = scenario.endsWith('closed');
  if (scenario === 'recovers') {
    // The gateway can replay the initial command while acquisition is pending.
    await run("handleControlFrame({...readConfig(), action:'recapture'})");
  } else if (superseded) {
    await run("handleControlFrame({action:'recapture',target_id:'replacement',capture_generation:2,expected_width:888,expected_height:456})");
  }
  if (disconnected) sockets[0].disconnect();
  await advance(99);
  assert.equal(ids.length, 1, 'no additional acquisition before 100 ms');
  await advance(100);
  await first;

  if (disconnected) {
    assert.equal(sockets[0].closeCalls, 0, 'do not close an already disconnected socket');
    assert.equal(state.lastError, null, 'disconnect during the wait is not a capture failure');
    assert.deepEqual(offers, [], 'the closed socket cannot carry an offer');
    assert.equal(ids.length, 1, 'do not acquire on a closed socket, even for a queued command');
    if (superseded) await assertReconnect(1050, 'source-99-2', 2, 'replacement');
    else await assertReconnect(1050, 'source-7-2');
    assert.deepEqual(ids.map(i => i.at), [0, 1050], 'no acquisition on the closed socket');
  } else if (scenario === 'retry-fails') {
    assertFailure(shutdownAbort());
    const failures = errorRecords(firstError);
    assert.equal(failures.length, 2, 'record both errors separately even though their text matches');
    assert.notEqual(failures[0], failures[1], 'the retry failure can be counted separately');
    await assertReconnect(1100, 'source-7-3');
    assert.deepEqual(ids.map(i => i.at), [0, 100, 1100], 'exactly two attempts before reconnect');
  } else {
    const [tab, target, generation] = scenario === 'superseded' ? [99, 'replacement', 2] : [7, 'fixture', 1];
    const freshID = 'source-' + tab + '-2';
    assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}, {tab, id: freshID, at: 100}], 'request one fresh ID for the winning command');
    assert.deepEqual(recordings, [freshID], 'record the winning tab exactly once');
    assert.deepEqual(offers, [offer(0, 100, generation, target)], 'offer on the original socket before the 1000 ms backoff');
    assert.equal(sockets[0].closeCalls, 0, 'never close the original socket');
    assert.equal(state.reconnectAttempts, 0, 'no reconnect after local recovery');
    assert.equal(statuses.includes('error'), false, 'a recovered capture never enters error status');
    assert.equal(state.lastError, null, 'a recovered capture has no terminal error');
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
`
