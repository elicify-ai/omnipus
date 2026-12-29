package captureext

import (
	"testing"
)

func TestEncoderCaptureAttemptStreamIDHangSecondSucceeds(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: ({targetTabId}) => {
    const id = nextID(targetTabId);
    if (ids.length === 1) return new Promise(() => {});
    return Promise.resolve(id);
  }};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    recordings.push(c.video.mandatory.chromeMediaSourceId);
    const stream = makeStream('second');
    streams.push(stream);
    return Promise.resolve(stream);
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt requests one stream ID');
  assert.equal(mediaCalls, 0, 'a hanging stream ID call never reaches getUserMedia');
  await advance(2999);
  assert.equal(ids.length, 1, 'no second attempt before 3 s');
  assert.equal(offers.length, 0, 'no offer while the first attempt hangs');
  await advance(3000);
  assert.equal(ids.length, 1, 'the timeout alone does not request the second stream ID yet');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'the second attempt requests a fresh stream ID after the 3 s limit');
  assert.deepEqual(ids[1], {tab: 7, id: 'source-7-2', at: 3100}, 'second attempt uses a fresh stream ID');
  assert.equal(mediaCalls, 1, 'second attempt calls getUserMedia once');
  assert.deepEqual(recordings, ['source-7-2'], 'second attempt captures with its fresh stream ID');
  assert.equal(offers.length, 1, 'second attempt sends one offer');
  assert.equal(offers[0].socket, 0, 'offer uses the open socket');
  assert.equal(offers[0].at, 3100, 'offer is sent as soon as the second attempt has its stream');
  assert.equal(offers[0].frame.capture_generation, 1, 'offer keeps the command generation');
  assert.equal(offers[0].frame.target_id, 'fixture', 'offer keeps the command target');
  assert.ok(timeoutLogLines().length >= 1, 'a log line says the first attempt took too long');
  assert.equal(statuses.includes('error'), false, 'winning second attempt never enters error status');
  assert.equal(state.lastError, null, 'winning second attempt publishes no terminal error');
  assert.equal(sockets[0].closeCalls, 0, 'winning second attempt keeps the socket open');
  assert.equal(state.reconnectAttempts, 0, 'winning second attempt does not schedule reconnect');
  assert.equal(run('currentStream'), streams[0], 'winning stream is installed');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after success');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptStreamHangSecondWinsLateStreamStopped(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  let firstStream, secondStream;
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirst = () => {
        firstStream = makeStream('first');
        resolve(firstStream);
      };
    });
    recordings.push(id);
    secondStream = makeStream('second');
    return Promise.resolve(secondStream);
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt requests its stream ID');
  assert.equal(mediaCalls, 1, 'first attempt reaches the hanging stream call');
  await advance(2999);
  assert.equal(ids.length, 1, 'no second attempt before 3 s');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'second attempt requests a fresh stream ID after the 3 s limit');
  assert.deepEqual(ids[1], {tab: 7, id: 'source-7-2', at: 3100}, 'second attempt gets a fresh stream ID');
  assert.equal(mediaCalls, 2, 'second attempt reaches getUserMedia');
  assert.deepEqual(recordings, ['source-7-2'], 'second attempt stream is the one captured');
  assert.equal(offers.length, 1, 'second attempt sends one offer');
  assert.equal(offers[0].at, 3100, 'offer is sent at the second attempt');
  assert.ok(timeoutLogLines().length >= 1, 'a log line says the first attempt took too long');
  assert.equal(run('currentStream'), secondStream, 'winning stream belongs to the second attempt');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after success');
  scheduleAt(5000, releaseFirst);
  await advance(5000);
  assert.deepEqual(stopsOf(firstStream), [1, 1], 'late first stream stops all its tracks at once');
  assert.deepEqual(stopsOf(secondStream), [0, 0], 'winning stream stays live');
  assert.equal(offers.length, 1, 'late first stream never sends an offer');
  assert.deepEqual(recordings, ['source-7-2'], 'late first stream is never used');
  assert.equal(run('currentStream'), secondStream, 'late first stream cannot replace the winner');
  assert.equal(state.lastError, null, 'late first stream publishes no error');
  assert.equal(statuses.includes('error'), false, 'late first stream never enters error status');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptSlowUnderLimitNoRetry(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let resolveMedia;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    recordings.push(c.video.mandatory.chromeMediaSourceId);
    return new Promise(resolve => {
      resolveMedia = () => {
        const stream = makeStream('slow');
        streams.push(stream);
        resolve(stream);
      };
    });
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.equal(ids.length, 1, 'one stream ID requested at the start');
  assert.equal(mediaCalls, 1, 'one stream call is pending');
  scheduleAt(2500, resolveMedia);
  await advance(2500);
  await flush();
  assert.equal(ids.length, 1, 'a slow 2.5 s attempt never requests a second stream ID');
  assert.equal(mediaCalls, 1, 'a slow 2.5 s attempt never makes a second stream call');
  assert.equal(offers.length, 1, 'slow attempt completes with one offer');
  assert.equal(offers[0].at, 2500, 'offer is sent when the slow stream arrives');
  assert.equal(timeoutLogLines().length, 0, 'slow attempt has no timeout log line');
  assert.equal(statuses.includes('error'), false, 'slow attempt never enters error status');
  assert.equal(state.lastError, null, 'slow attempt has no terminal error');
  assert.equal(run('currentStream'), streams[0], 'slow attempt stream is installed');
  assert.deepEqual(stopsOf(streams[0]), [0, 0], 'slow attempt tracks stay live');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after slow success');
  await advance(5000);
  assert.equal(ids.length, 1, 'no second attempt appears after complete success');
  assert.equal(mediaCalls, 1, 'no second stream call appears after complete success');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptSlowStreamIDCountsTowardLimit(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let idResolve;
  let mediaCalls = 0;
  let releaseFirstMedia;
  let firstStream, secondStream;
  sandbox.chrome.tabCapture = {getMediaStreamId: ({targetTabId}) => {
    if (ids.length === 0) {
      const id = nextID(targetTabId);
      return new Promise(resolve => { idResolve = () => resolve(id); });
    }
    return Promise.resolve(nextID(targetTabId));
  }};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirstMedia = () => {
        firstStream = makeStream('first');
        resolve(firstStream);
      };
    });
    recordings.push(id);
    secondStream = makeStream('second');
    return Promise.resolve(secondStream);
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'attempt starts with a slow stream ID lookup');
  scheduleAt(2000, idResolve);
  await advance(2000);
  assert.equal(mediaCalls, 1, 'media request starts once the stream ID arrives at 2 s');
  await advance(2999);
  assert.equal(ids.length, 1, 'no second attempt before 3 s from the start of the attempt');
  assert.equal(offers.length, 0, 'no offer while the first stream call is pending');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'attempt limit includes the stream ID call and the stream call together');
  assert.deepEqual(ids[1], {tab: 7, id: 'source-7-2', at: 3100}, 'second attempt uses a fresh stream ID');
  assert.equal(mediaCalls, 2, 'second attempt reaches getUserMedia');
  assert.deepEqual(recordings, ['source-7-2'], 'second attempt stream wins');
  assert.equal(offers.length, 1, 'second attempt sends one offer');
  assert.equal(offers[0].at, 3100, 'offer is sent as soon as the second attempt has a stream');
  scheduleAt(4000, releaseFirstMedia);
  await advance(4000);
  assert.deepEqual(stopsOf(firstStream), [1, 1], 'late first stream from slow attempt is stopped');
  assert.deepEqual(stopsOf(secondStream), [0, 0], 'second attempt stream stays live');
  assert.equal(offers.length, 1, 'late first stream sends no offer');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptFirstSlowSecondRefusedUsesFirst(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  const streams = [];
  const mediaRequests = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    mediaRequests.push({id, at: now, call: mediaCalls});
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirst = () => {
        recordings.push(id);
        const stream = makeStream('first');
        streams.push(stream);
        resolve(stream);
      };
    });
    return Promise.reject(new Error('Cannot capture a tab with an active stream'));
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt starts');
  await advance(2999);
  assert.equal(ids.length, 1, 'no second attempt before 3 s');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'second attempt requests a fresh stream ID after the 3 s limit');
  assert.deepEqual(ids[1], {tab: 7, id: 'source-7-2', at: 3100}, 'refused second attempt used a fresh stream ID');
  assert.equal(mediaCalls, 2, 'second attempt calls getUserMedia');
  assert.deepEqual(mediaRequests, [
    {id: 'source-7-1', at: 0, call: 1},
    {id: 'source-7-2', at: 3100, call: 2},
  ], 'second attempt used a new stream ID and was refused');
  assert.equal(offers.length, 0, 'refused second attempt sends no offer');
  assert.equal(statuses.includes('error'), false, 'refused second attempt does not enter error status');
  assert.equal(state.lastError, null, 'refused second attempt publishes no terminal error');
  assert.equal(sockets[0].closeCalls, 0, 'refused second attempt does not close the socket');
  assert.equal(state.reconnectAttempts, 0, 'refused second attempt does not schedule reconnect');
  await advance(3999);
  assert.equal(offers.length, 0, 'capture keeps waiting for the open first attempt');
  assert.equal(state.lastError, null, 'waiting after a refused second attempt publishes no error');
  assert.equal(statuses.includes('error'), false, 'waiting after a refused second attempt stays out of error status');
  scheduleAt(4000, releaseFirst);
  await advance(4000);
  assert.deepEqual(recordings, ['source-7-1'], 'late first stream is used after the second attempt was refused');
  assert.equal(offers.length, 1, 'late first stream sends one offer');
  assert.equal(offers[0].at, 4000, 'offer is sent when the first stream arrives');
  assert.equal(offers[0].frame.capture_generation, 1, 'offer keeps the command generation');
  assert.equal(offers[0].frame.target_id, 'fixture', 'offer keeps the command target');
  assert.equal(run('currentStream'), streams[0], 'late first stream becomes the current stream');
  assert.deepEqual(stopsOf(streams[0]), [0, 0], 'used first stream tracks stay live');
  assert.equal(timeoutLogLines().length >= 1, true, 'first attempt timeout is logged');
  assert.equal(statuses.includes('error'), false, 'recovered capture never enters error status');
  assert.equal(state.lastError, null, 'recovered capture has no terminal error');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after success through a refused second attempt');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptFirstSlowSecondFasterUsesSecond(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  let releaseSecond;
  let firstStream, secondStream;
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirst = () => {
        firstStream = makeStream('first');
        resolve(firstStream);
      };
    });
    return new Promise(resolve => {
      releaseSecond = () => {
        recordings.push(id);
        secondStream = makeStream('second');
        resolve(secondStream);
      };
    });
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt starts');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'second attempt requests a fresh stream ID after the 3 s limit');
  assert.deepEqual(ids[1], {tab: 7, id: 'source-7-2', at: 3100}, 'second attempt gets a fresh stream ID');
  assert.equal(mediaCalls, 2, 'second attempt reaches getUserMedia');
  assert.equal(offers.length, 0, 'no offer while both attempts are pending');
  scheduleAt(3200, releaseSecond);
  await advance(3200);
  assert.deepEqual(recordings, ['source-7-2'], 'faster second stream is used');
  assert.equal(offers.length, 1, 'faster second stream sends one offer');
  assert.equal(offers[0].at, 3200, 'offer is sent when the second stream arrives');
  assert.equal(run('currentStream'), secondStream, 'faster second stream becomes current');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after the second stream wins');
  scheduleAt(5000, releaseFirst);
  await advance(5000);
  assert.deepEqual(stopsOf(firstStream), [1, 1], 'slower first stream stops all its tracks on arrival');
  assert.deepEqual(stopsOf(secondStream), [0, 0], 'winning second stream stays live');
  assert.equal(offers.length, 1, 'slower first stream sends no offer');
  assert.deepEqual(recordings, ['source-7-2'], 'slower first stream is never used');
  assert.equal(run('currentStream'), secondStream, 'slower first stream cannot replace the winner');
  assert.equal(state.lastError, null, 'losing stream publishes no error');
  assert.equal(statuses.includes('error'), false, 'losing stream never enters error status');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptNewerCommandDuringHang(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  let releaseSecond;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirst = () => {
        const stream = makeStream('old');
        streams.push(stream);
        resolve(stream);
      };
    });
    return new Promise(resolve => {
      releaseSecond = () => {
        recordings.push(id);
        const stream = makeStream('new');
        streams.push(stream);
        resolve(stream);
      };
    });
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt starts for the fixture tab');
  await advance(1000);
  await run("handleControlFrame({action:'recapture',target_id:'replacement',capture_generation:2,expected_width:888,expected_height:456})");
  await flush();
  assert.equal(ids.length, 1, 'newer command queues behind the hanging attempt');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'second attempt starts after the 3 s limit with the newest command');
  assert.deepEqual(ids[1], {tab: 99, id: 'source-99-2', at: 3100}, 'second attempt uses the newest target and a fresh stream ID');
  assert.equal(mediaCalls, 2, 'second attempt reaches getUserMedia');
  assert.equal(offers.length, 0, 'no offer while the newest attempt is pending');
  scheduleAt(4000, releaseFirst);
  await advance(4000);
  assert.deepEqual(stopsOf(streams[0]), [1, 1], 'old stream arriving after the newer command is stopped at once');
  assert.equal(offers.length, 0, 'old stream cannot send an offer after the newer command');
  assert.deepEqual(recordings, [], 'old stream is never used');
  assert.equal(run('currentStream'), null, 'old stream never becomes current');
  scheduleAt(5000, releaseSecond);
  await advance(5000);
  assert.deepEqual(recordings, ['source-99-2'], 'newest command stream is used');
  assert.equal(offers.length, 1, 'newest command sends one offer');
  assert.equal(offers[0].at, 5000, 'offer is sent when the newest stream arrives');
  assert.equal(offers[0].frame.capture_generation, 2, 'offer carries the newest command generation');
  assert.equal(offers[0].frame.target_id, 'replacement', 'offer carries the newest command target');
  assert.equal(run('currentStream'), streams[1], 'newest stream becomes current');
  assert.deepEqual(stopsOf(streams[1]), [0, 0], 'newest stream tracks stay live');
  assert.equal(statuses.includes('error'), false, 'newer command recovery never enters error status');
  assert.equal(state.lastError, null, 'newer command recovery has no terminal error');
  assert.equal(sockets[0].closeCalls, 0, 'newer command recovery keeps the socket open');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after success');
  await opening;
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptShutdownDuringHangNoRetry(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    return new Promise(resolve => {
      releaseFirst = () => {
        const stream = makeStream('late');
        streams.push(stream);
        resolve(stream);
      };
    });
  }}};
  run('connectOnce(readConfig())');
  sockets[0].open();
  await flush();
  assert.equal(mediaCalls, 1, 'first attempt reaches the hanging stream call');
  await advance(500);
  await run("handleControlFrame({action:'shutdown'})");
  await flush();
  assert.equal(status, 'shutdown', 'shutdown is applied');
  await advance(14000);
  assert.equal(ids.length, 1, 'shutdown prevents any second stream ID request');
  assert.equal(mediaCalls, 1, 'shutdown prevents any second stream call');
  assert.equal(offers.length, 0, 'shutdown sends no offer');
  assert.equal(state.lastError, null, 'shutdown publishes no capture error');
  assert.equal(sockets.length, 1, 'shutdown does not create another connection');
  assert.equal(state.reconnectAttempts, 0, 'shutdown does not schedule reconnect');
  scheduleAt(15000, releaseFirst);
  await advance(15000);
  assert.deepEqual(stopsOf(streams[0]), [1, 1], 'stream arriving after shutdown stops all its tracks');
  assert.equal(run('currentStream'), null, 'stream arriving after shutdown is never installed');
  assert.equal(offers.length, 0, 'stream arriving after shutdown sends no offer');
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptClosedConnectionDuringHangNoRetry(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    return new Promise(resolve => {
      releaseFirst = () => {
        const stream = makeStream('late');
        streams.push(stream);
        resolve(stream);
      };
    });
  }}};
  run('connectOnce(readConfig())');
  sockets[0].open();
  await flush();
  assert.equal(mediaCalls, 1, 'first attempt reaches the hanging stream call');
  await advance(500);
  sockets[0].disconnect();
  await flush();
  await advance(1500);
  assert.equal(sockets.length, 2, 'disconnected socket schedules its replacement connection');
  await advance(3000);
  assert.equal(ids.length, 1, 'connection close prevents the 3 s timeout from starting a second attempt');
  await advance(3100);
  assert.equal(ids.length, 1, 'closed connection gets no second stream ID request');
  assert.equal(mediaCalls, 1, 'closed connection gets no second stream call');
  await advance(14000);
  assert.equal(offers.length, 0, 'closed connection carries no offer');
  assert.equal(state.lastError, null, 'connection close is not a capture error');
  assert.equal(sockets[0].closeCalls, 0, 'already disconnected socket is not closed again');
  assert.equal(state.reconnectAttempts, 1, 'disconnect schedules one reconnect');
  scheduleAt(15000, releaseFirst);
  await advance(15000);
  assert.deepEqual(stopsOf(streams[0]), [1, 1], 'stream arriving after connection close stops all its tracks');
  assert.equal(run('currentStream'), null, 'stream arriving after connection close is never installed');
  assert.equal(offers.length, 0, 'stream arriving after connection close sends no offer');
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptRefusedSecondFirstAfterEndStopped(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirst = () => {
        const stream = makeStream('first');
        streams.push(stream);
        resolve(stream);
      };
    });
    return Promise.reject(new Error('Cannot capture a tab with an active stream'));
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt starts');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'second attempt requests a fresh stream ID after the 3 s limit');
  assert.equal(mediaCalls, 2, 'second attempt reaches getUserMedia and is refused');
  await advance(13099);
  assert.equal(offers.length, 0, 'no offer while the first attempt is still open');
  assert.equal(state.lastError, null, 'refused second attempt does not end the wait early');
  assert.equal(statuses.includes('error'), false, 'refused second attempt stays out of error status');
  assert.equal(sockets[0].closeCalls, 0, 'refused second attempt does not close the socket');
  await advance(13100);
  assert.equal(typeof state.lastError, 'string', 'capture failure publishes a terminal error string');
  assert.ok(state.lastError.length > 0, 'capture failure publishes a nonempty terminal error');
  assert.equal(statuses.filter(s => s === 'error').length, 1, 'both attempts ending publishes one error status');
  assert.equal(statuses.includes('error'), true, 'capture failure is reported as error status');
  assert.equal(status, 'reconnecting', 'failed capture enters the existing reconnect path');
  assert.equal(sockets[0].closeCalls, 1, 'failed capture closes the failed socket once');
  assert.equal(state.reconnectAttempts, 1, 'failed capture schedules one reconnect');
  assert.equal(offers.length, 0, 'failed capture sends no offer');
  assert.deepEqual(remainingDelays(), [1000], 'only the reconnect backoff timer remains after failure');
  scheduleAt(13200, releaseFirst);
  await advance(13200);
  assert.deepEqual(stopsOf(streams[0]), [1, 1], 'stream arriving after the end stops all its tracks');
  assert.equal(offers.length, 0, 'stream arriving after the end sends no offer');
  assert.deepEqual(recordings, [], 'stream arriving after the end is never used');
  assert.equal(run('currentStream'), null, 'stream arriving after the end is never installed');
`+encoderCaptureClockEndJS)
}

func TestEncoderCaptureAttemptBothHangEndsThenNewCommandRecords(t *testing.T) {
	runEncoderReliabilityJS(t, encoderCaptureClockPreludeJS+`
  let mediaCalls = 0;
  let releaseFirst;
  let releaseSecond;
  const streams = [];
  sandbox.chrome.tabCapture = {getMediaStreamId: async ({targetTabId}) => nextID(targetTabId)};
  sandbox.navigator = {mediaDevices: {getUserMedia: c => {
    mediaCalls++;
    const id = c.video.mandatory.chromeMediaSourceId;
    if (mediaCalls === 1) return new Promise(resolve => {
      releaseFirst = () => {
        const stream = makeStream('first');
        streams.push(stream);
        resolve(stream);
      };
    });
    if (mediaCalls === 2) return new Promise(resolve => {
      releaseSecond = () => {
        const stream = makeStream('second');
        streams.push(stream);
        resolve(stream);
      };
    });
    recordings.push(id);
    const stream = makeStream('third');
    streams.push(stream);
    return Promise.resolve(stream);
  }}};
  run('connectOnce(readConfig())');
  const opening = sockets[0].open();
  await flush();
  assert.deepEqual(ids, [{tab: 7, id: 'source-7-1', at: 0}], 'first attempt starts');
  await advance(2999);
  assert.equal(ids.length, 1, 'no second attempt before 3 s');
  await advance(3000);
  assert.equal(ids.length, 1, 'timeout alone does not start the second attempt');
  await advance(3099);
  assert.equal(ids.length, 1, 'no second attempt before the 100 ms retry delay');
  await advance(3100);
  assert.equal(ids.length, 2, 'second attempt requests a fresh stream ID after the 3 s limit');
  assert.deepEqual(ids[1], {tab: 7, id: 'source-7-2', at: 3100}, 'second attempt uses a fresh stream ID');
  assert.equal(mediaCalls, 2, 'second attempt reaches getUserMedia');
  await advance(13099);
  assert.equal(offers.length, 0, 'no offer while both attempts are pending');
  assert.equal(state.lastError, null, 'capture is still waiting before the 10 s end');
  assert.equal(statuses.includes('error'), false, 'capture stays out of error status before the 10 s end');
  assert.equal(sockets[0].closeCalls, 0, 'socket stays open before the 10 s end');
  await advance(13100);
  assert.equal(typeof state.lastError, 'string', 'capture failure publishes a terminal error string');
  assert.ok(state.lastError.length > 0, 'capture failure publishes a nonempty terminal error');
  assert.equal(statuses.filter(s => s === 'error').length, 1, 'both attempts ending publishes one error status');
  assert.equal(statuses.includes('error'), true, 'capture failure is reported as error status');
  assert.equal(status, 'reconnecting', 'failed capture enters the existing reconnect path');
  assert.equal(sockets[0].closeCalls, 1, 'failed capture closes the failed socket once');
  assert.equal(state.reconnectAttempts, 1, 'failed capture schedules one reconnect');
  assert.equal(offers.length, 0, 'failed capture sends no offer');
  assert.deepEqual(remainingDelays(), [1000], 'only the reconnect backoff timer remains after failure');
  scheduleAt(13200, releaseFirst);
  await advance(13200);
  assert.deepEqual(stopsOf(streams[0]), [1, 1], 'first late stream after the end is stopped');
  assert.equal(run('currentStream'), null, 'first late stream is never installed');
  scheduleAt(13300, releaseSecond);
  await advance(13300);
  assert.deepEqual(stopsOf(streams[1]), [1, 1], 'second late stream after the end is stopped');
  assert.equal(run('currentStream'), null, 'second late stream is never installed');
  assert.equal(offers.length, 0, 'late streams send no offer');
  assert.deepEqual(recordings, [], 'late streams are never used');
  assert.equal(ids.length, 2, 'no extra attempt before reconnect backoff finishes');
  await advance(14100);
  assert.equal(sockets.length, 2, 'failed capture reconnects after the normal backoff');
  await sockets[1].open();
  await flush();
  assert.equal(offers.length, 1, 'new command after reconnect records again');
  assert.equal(offers[0].socket, 1, 'new offer uses the reconnected socket');
  assert.equal(offers[0].at, 14100, 'new offer is sent on the new connection');
  assert.equal(offers[0].frame.capture_generation, 1, 'new command keeps its generation');
  assert.equal(offers[0].frame.target_id, 'fixture', 'new command keeps its target');
  assert.deepEqual(recordings, ['source-7-3'], 'new command obtains a fresh stream');
  assert.equal(ids.length, 3, 'new command requests one fresh stream ID');
  assert.deepEqual(ids[2], {tab: 7, id: 'source-7-3', at: 14100}, 'new command uses a fresh stream ID');
  assert.equal(run('currentStream'), streams[2], 'new command stream becomes current');
  assert.deepEqual(stopsOf(streams[2]), [0, 0], 'new command stream stays live');
  assert.equal(sockets[1].closeCalls, 0, 'new command keeps the reconnected socket open');
  assert.deepEqual(remainingDelays(), [10000], 'only the normal offer-answer timer remains after the new command succeeds');
`+encoderCaptureClockEndJS)
}

const encoderCaptureClockPreludeJS = `
(async () => {
  let now = 0, nextTimer = 0;
  const timers = new Map();
  const flush = () => new Promise(resolve => setImmediate(resolve));
  sandbox.setTimeout = (fn, delay) => {
    const id = ++nextTimer;
    timers.set(id, {fn, at: now + delay});
    return id;
  };
  sandbox.clearTimeout = id => { timers.delete(id); };
  sandbox.setInterval = () => ++nextTimer;
  sandbox.clearInterval = () => {};
  function scheduleAt(at, fn) {
    const id = ++nextTimer;
    timers.set(id, {fn, at});
    return id;
  }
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
    await flush();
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
    {id: 'fixture', type: 'page', tabId: 7},
    {id: 'replacement', type: 'page', tabId: 99},
  ]};
  sandbox.RTCPeerConnection = class {
    constructor() {
      this.iceGatheringState = 'complete';
      this.connectionState = 'new';
      this.iceConnectionState = 'new';
      this.senders = [];
    }
    addTrack(track) {
      this.senders.push({track, getParameters: () => ({encodings: []}), setParameters: async () => {}});
    }
    getSenders() { return this.senders; }
    getTransceivers() { return []; }
    async createOffer() { return {sdp: 'v=0\r\n'}; }
    async setLocalDescription(offer) { this.localDescription = offer; }
    close() {}
  };

  function nextID(targetTabId) {
    const id = 'source-' + targetTabId + '-' + (ids.length + 1);
    ids.push({tab: targetTabId, id, at: now});
    return id;
  }
  function makeTrack(kind) {
    const track = {
      kind,
      label: 'synthetic-' + kind,
      readyState: 'live',
      stops: 0,
      stop() { this.stops++; this.readyState = 'ended'; },
      getSettings: () => ({}),
    };
    return track;
  }
  function makeStream(label) {
    const tracks = [makeTrack('video'), makeTrack('audio')];
    tracks.forEach(track => { track.label = label + '-' + track.kind; });
    return {
      label,
      tracks,
      getTracks: () => tracks,
      getVideoTracks: () => [tracks[0]],
      getAudioTracks: () => [tracks[1]],
    };
  }
  const stopsOf = stream => stream.tracks.map(track => track.stops);
  const remainingDelays = () => [...timers.values()].map(timer => timer.at - now).sort((a, b) => a - b);
  const historyText = () => Array.from(state.history, item => String(item.evt));
  const timeoutLogLines = () => historyText().filter(line =>
    /too long|tim(?:ed)?[ -]?out|timeout/i.test(line));
`
const encoderCaptureClockEndJS = `
})().catch(error => { console.error(error); process.exitCode = 1; });
`
