import json
import os
import re
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit

MODEL = os.environ['OMNIPUS_E2E_PRIMARY_MODEL']

def text(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return '\n'.join(p['text'] for p in content if isinstance(p, dict) and isinstance(p.get('text'), str))
    return ''

def user_intent(messages):
    # Omnipus sometimes appends tool/time notes in the user role. Match the latest
    # actual test instruction, not those notes, and only read results after it.
    for i in reversed(range(len(messages))):
        if messages[i].get('role') != 'user':
            continue
        prompt = text(messages[i].get('content'))
        path = re.search(r'\bCall serve_web with path ["“]([^"”]+)["”]', prompt, re.I)
        if path and 'LIVE_PROBE_READY' in prompt:
            click = bool(re.search(r'\bCall browser_click with selector ["“]body["”]', prompt, re.I))
            return 'probe', path[1], click, messages[i + 1:]
        if re.search(r'\b(?:browser_navigate|browser_handover)\b', prompt, re.I):
            if 'https://example.com' in prompt or re.search(r'\bbrowser_handover\b', prompt, re.I):
                return 'handover', prompt, False, messages[i + 1:]
    raise ValueError('unrecognized test prompt')

def tool_history(messages):
    calls, results = {}, {}
    for message in messages:
        if message.get('role') == 'assistant':
            for call in message.get('tool_calls') or []:
                calls[call['id']] = json.loads(call['function']['arguments']), call['function']['name']
        elif message.get('role') == 'tool':
            match = calls.get(message.get('tool_call_id'))
            if match:
                args, name = match
                if name == 'ToolSearch':
                    for loaded in args['names']:
                        results['load:' + loaded] = message['content']
                else:
                    results[name] = message['content']
    return results

def tool_json(results, name):
    try:
        raw = re.sub(r'^\s*\[UNTRUSTED_CONTENT\]\s*|\s*\[/UNTRUSTED_CONTENT\]\s*$', '', text(results[name]))
        reply, _ = json.JSONDecoder().raw_decode(raw[raw.index('{'):])
        if isinstance(reply, dict):
            return reply
    except ValueError:
        pass
    raise ValueError(f'{name} produced no successful JSON result: ' + re.sub(r'\S{41,}', '[MASKED]', text(results[name]))[:200])

def requested_reason(prompt):
    match = re.search(r'\breason["”`]?(?:\s+equal\s+to|\s+of|\s+is)?\s*[:=]?\s*["“`]([^"”`]+)["”`]', prompt, re.I)
    if not match:
        match = re.search(r"\breason\s*[:=]?\s*'([^']+)'", prompt, re.I)
    if not match:
        match = re.search(r'\breason\s*[:=]\s*([^\n]+)', prompt, re.I)
    if not match:
        match = re.search(r'\breason saying (?:that )?([^.\n]+)', prompt, re.I)
    if not match or not match[1].strip():
        raise ValueError('browser_handover prompt did not provide an extractable reason')
    return match[1].strip()

def next_reply(body):
    intent, arg, click, history = user_intent(body['messages'])
    results = tool_history(history)
    offered = {t['function']['name'] for t in body.get('tools', []) if t.get('type') == 'function'}

    def call(name, args):
        if name in offered:
            print(f'MODEL call {name}', flush=True)
            return name, args
        if 'ToolSearch' not in offered or 'load:' + name in results:
            raise ValueError(f'{name} is not offered after discovery, or ToolSearch is missing')
        print(f'MODEL load {name} through ToolSearch', flush=True)
        return 'ToolSearch', {'names': [name]}

    if intent == 'probe':
        if 'serve_web' not in results:
            return call('serve_web', {'path': arg})
        url = tool_json(results, 'serve_web').get('url')
        if not isinstance(url, str) or urlsplit(url).scheme not in ('http', 'https') or not urlsplit(url).netloc:
            raise ValueError('serve_web returned no HTTP preview URL')
        if 'browser_navigate' not in results:
            return call('browser_navigate', {'url': url})
        if not tool_json(results, 'browser_navigate').get('url'):
            raise ValueError('browser_navigate did not open the preview')
        if click and 'browser_click' not in results:
            return call('browser_click', {'selector': 'body'})
        if click and tool_json(results, 'browser_click').get('success') is not True:
            raise ValueError('browser_click did not succeed')
        print(f'MODEL finished probe ({"with click" if click else "without click"})', flush=True)
        return 'LIVE_PROBE_READY'

    wants_handover = bool(re.search(r'\bbrowser_handover\b', arg, re.I))
    if 'https://example.com' in arg:
        if 'browser_navigate' not in results:
            return call('browser_navigate', {'url': 'https://example.com'})
        if not tool_json(results, 'browser_navigate').get('url'):
            raise ValueError('browser_navigate did not open example.com')
    if wants_handover:
        if 'browser_handover' not in results:
            return call('browser_handover', {'reason': requested_reason(arg), 'person_asked': True})
        if 'the person was asked' not in text(results['browser_handover']):
            raise ValueError('browser_handover did not report a successful handover')
        return 'Please take over in the browser and message me when you are done.'
    return 'I opened example.com.'

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass  # Never print request headers, prompts, result contents, or preview URLs.

    def send_json(self, status, body):
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())

    def do_GET(self):
        if self.path in ('/models', '/v1/models'):
            self.send_json(200, {'object': 'list', 'data': [{'id': MODEL, 'object': 'model', 'context_length': 200000}]})
        else:
            self.send_json(404, {'error': {'message': 'unknown stand-in GET route'}})

    def do_POST(self):
        if self.path not in ('/chat/completions', '/v1/chat/completions'):
            self.send_json(404, {'error': {'message': 'unknown stand-in POST route'}})
            return
        try:
            body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
            if body.get('model') != MODEL:
                raise ValueError('unexpected model')
            reply = next_reply(body) if body.get('stream') or body.get('tools') else 'probe ok'
        except (ValueError, TypeError, KeyError) as exc:
            detail = str(exc) if type(exc) is ValueError else 'malformed model request'
            print(f'MODEL ERROR {detail}', flush=True)
            self.send_json(400, {'error': {'message': detail}})
            return
        ident = 'chatcmpl-' + uuid.uuid4().hex[:20]
        base = {'id': ident, 'created': 1, 'model': MODEL}
        message = {'role': 'assistant', 'content': None}
        if isinstance(reply, tuple):
            name, args = reply
            tool = {'id': 'call_' + uuid.uuid4().hex[:20], 'type': 'function',
                    'function': {'name': name, 'arguments': json.dumps(args)}}
            message['tool_calls'] = [tool]
            delta, finish = {'tool_calls': [{'index': 0, **tool}]}, 'tool_calls'
        else:
            message['content'] = reply
            delta, finish = {'content': reply}, 'stop'
        if not body.get('stream'):
            self.send_json(200, {**base, 'object': 'chat.completion',
                           'choices': [{'index': 0, 'message': message, 'finish_reason': finish}],
                           'usage': {'prompt_tokens': 1, 'completion_tokens': 1, 'total_tokens': 2}})
            return
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        try:
            for update, end in (({'role': 'assistant'}, None), (delta, None), ({}, finish)):
                chunk = {**base, 'object': 'chat.completion.chunk',
                         'choices': [{'index': 0, 'delta': update, 'finish_reason': end}]}
                self.wfile.write(f'data: {json.dumps(chunk)}\n\n'.encode())
            self.wfile.write(b'data: [DONE]\n\n')
        except (BrokenPipeError, ConnectionResetError):
            pass  # A real Stop can close the model HTTP request.

if __name__ == '__main__':
    ThreadingHTTPServer(('127.0.0.1', 1234), Handler).serve_forever()
