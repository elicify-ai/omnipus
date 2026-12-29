"""Generate private measurement-only patch from exact commit; do not touch working product files."""
from difflib import unified_diff
from pathlib import Path
import subprocess
import sys

commit, destination = sys.argv[1:]
encoder='pkg/tools/browser/captureext/embedded/encoder.js'
ingest='pkg/gateway/browser_capture_ingest.go'


def patch(source, changes):
    ref = f':{source}' if commit=='staged' else f'{commit}:{source}'
    before=Path(source).read_text() if commit=='tree' else subprocess.check_output(['git','show',ref],text=True)
    after=before
    for a,b in changes:
        if after.count(a)!=1:
            raise SystemExit(f'OPEN: nonunique overlay anchor {source}: {a!r}')
        after=after.replace(a,b,1)
    diff=''.join(unified_diff(before.splitlines(keepends=True),after.splitlines(keepends=True),fromfile='a/'+source,tofile='b/'+source,n=2))
    return 'diff --git a/'+source+' b/'+source+'\n'+diff,after


enc_changes=[
    ("const LOG_PREFIX = '[omnipus-capture]';",r'''const LOG_PREFIX = '[omnipus-capture]';

// Private capture-reconnect measurement. No transport hooks or timing changes.
const lvSocketIDs = new WeakMap();
let lvSocketSequence = 0;
let lvTraceSequence = 0;
function lvTraceText(arg) {
  const text = typeof arg === 'string' ? arg : arg instanceof Error || arg instanceof DOMException ? String(arg) :
    (arg === null || ['number', 'boolean', 'undefined'].includes(typeof arg) ? String(arg) : '[object]');
  return text.replace(/(?:https?|wss?):\/\/[^\s"']+/gi, '[URL]')
    .replace(/((?:token|authorization|cookie|secret|password|stream.?id)[\s"']*[:=][\s"']*)[^\s,"']+/gi, '$1[redacted]')
    .slice(0, 1000);
}
function lvCaptureTrace(event, fields, socket = ws) {
  try {
    emitLVCapture(event, { sequence: ++lvTraceSequence, socket_id: socket ? lvSocketIDs.get(socket) ?? null : null,
      encoder_attempt: captureGeneration, ...fields });
  } catch (_) { /* Instrumentation cannot change capture. */ }
}'''),
    ("  console.warn(LOG_PREFIX, ...args);", "  lvCaptureTrace('encoder_warn', { message: args.map(lvTraceText).join(' ') });\n  console.warn(LOG_PREFIX, ...args);"),
    ("function record(evt) {\n", "function record(evt) {\n  lvCaptureTrace('encoder_record', { message: lvTraceText(evt) });\n"),
    ("  const streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tabId });", "  lvCaptureTrace('stream_id_requested', { generation: command.capture_generation, tab_id: tabId, target_id: command.target_id });\n  const streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tabId });\n  lvCaptureTrace('stream_id_obtained', { generation: command.capture_generation, tab_id: tabId, target_id: command.target_id, stale: !current() });"),
    ("  const stream = await navigator.mediaDevices.getUserMedia({\n", "  lvCaptureTrace('media_requested', { generation: command.capture_generation, tab_id: tabId, target_id: command.target_id });\n  let stream;\n  try {\n  stream = await navigator.mediaDevices.getUserMedia({\n"),
    ("  });\n\n  if (!current()) {\n    stream.getTracks().forEach((track) => track.stop());", "  });\n  } catch (error) {\n    lvCaptureTrace('media_rejected', { generation: command.capture_generation, tab_id: tabId, target_id: command.target_id, message: lvTraceText(error), shutdown_abort: String(error) === 'AbortError: Failed due to shutdown' });\n    throw error;\n  }\n\n  lvCaptureTrace('media_obtained', { generation: command.capture_generation, tab_id: tabId, target_id: command.target_id, stale: !current() });\n  if (!current()) {\n    stream.getTracks().forEach((track) => track.stop());"),
    ("    record('capture attempt FAILED: ' + error);\n    forWs.close();", "    record('capture attempt FAILED: ' + error);\n    lvCaptureTrace('attempt_closing_socket', { generation: command.capture_generation, target_id: command.target_id, message: lvTraceText(error), failed_attempt: generation }, forWs);\n    forWs.close();"),
    ("  const action = msg.action;\n  record('control frame: action='", "  const action = msg.action;\n  lvCaptureTrace('ingest_control_received', { action, generation: msg.capture_generation ?? null, target_id: msg.target_id ?? null,\n    expected_width: msg.expected_width ?? null, expected_height: msg.expected_height ?? null });\n  record('control frame: action='"),
    ("  ws = new WebSocket(cfg.ingestUrl);\n\n  ws.addEventListener('open', async () => {", "  ws = new WebSocket(cfg.ingestUrl);\n  const observedSocket = ws;\n  lvSocketIDs.set(observedSocket, ++lvSocketSequence);\n  lvCaptureTrace('ingest_socket_created', {}, observedSocket);\n\n  ws.addEventListener('open', async () => {\n    lvCaptureTrace('ingest_socket_open', {}, observedSocket);"),
    ("  ws.addEventListener('close', () => {", "  ws.addEventListener('close', (event) => {\n    lvCaptureTrace('ingest_socket_close', { code: event.code, reason: lvTraceText(event.reason), clean: event.wasClean }, observedSocket);"),
]
go_changes=[
    ('\t\terr := ic.sendJSONContext(ctx, frame, current)\n\t\tif isCaptureIngestTransportError(err) {', '\t\terr := ic.sendJSONContext(ctx, frame, current)\n\t\tslog.Debug("capture-ingest: recapture write", "wall_ms", time.Now().UnixMilli(), "generation", generation, "target_id", state.TargetID, "width", state.Width, "height", state.Height, "sent", err == nil)\n\t\tif isCaptureIngestTransportError(err) {'),
    ('\tdefer cs.UnbindIngest(epoch)\n', '\tslog.Debug("capture-ingest: bound socket", "wall_ms", time.Now().UnixMilli(), "epoch", epoch)\n\tdefer cs.UnbindIngest(epoch)\n'),
    ('\t\tif err != nil {\n\t\t\tcancel(err)\n\t\t\treturn\n\t\t}\n\t\treceived := time.Now()', '\t\tif err != nil {\n\t\t\tslog.Debug("capture-ingest: socket read ended", "wall_ms", time.Now().UnixMilli(), "epoch", epoch, "error", err)\n\t\t\tcancel(err)\n\t\t\treturn\n\t\t}\n\t\treceived := time.Now()'),
]
enc, rendered=patch(encoder,enc_changes)
go,_=patch(ingest,go_changes)
viewport,_=patch('pkg/tools/browser/live_viewport_frame.go',[
    ('\t"github.com/chromedp/cdproto/page"\n','\t"github.com/chromedp/cdproto/page"\n\t"github.com/chromedp/chromedp"\n'),
    ('func (av *liveViewApplyViewportAdmitted) logOutcome() {\n\tfields := map[string]any{', '''func (av *liveViewApplyViewportAdmitted) logOutcome() {
	var diagTarget string
	if ctx := chromedp.FromContext(av.tabCtx); ctx != nil && ctx.Target != nil {
		diagTarget = string(ctx.Target.TargetID)
	}
	fields := map[string]any{
		"diag_target_id":      diagTarget,
		"diag_wall_ms":        time.Now().UnixMilli(),'''),
])
folder=Path(destination)
(folder/'capture-trace.patch').open('x').write(enc+go+viewport)
(folder/'instrumented-encoder.js').open('x').write(rendered)
