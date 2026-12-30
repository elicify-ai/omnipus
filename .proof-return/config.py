import json
import os
from pathlib import Path
import sys

provider, model = os.environ['OMNIPUS_E2E_PRIMARY_PROVIDER'], os.environ['OMNIPUS_E2E_PRIMARY_MODEL']
fixture = Path('tests/e2e/e2e-model.json')
original = json.loads(fixture.read_text())
original['fallback'] = {'provider': provider, 'model': model, 'api_key_ref': 'LMSTUDIO_API_KEY'}
if fixture.read_text() != json.dumps(original, indent=2) + '\n':
    fixture.write_text(json.dumps(original, indent=2) + '\n')
config = {
    'version': 1,
    'gateway': {'port': int(sys.argv[3]), 'dev_mode_bypass': True},
    'sandbox': {'audit_log': True, 'tool_policies': {'delegate': 'allow'}},
    'agents': {'defaults': {'default_model': {'provider': provider, 'model': model}, 'auto_recap_enabled': True}},
    'providers': [{'provider': provider, 'model': model, 'api_base': sys.argv[2]}],
    'channels': {'whatsapp': {'type': 'whatsapp', 'enabled': False}},
    'tools': {'browser': {'exec_path': os.environ['OMNIPUS_TOOLS_BROWSER_EXEC_PATH']}},
}
with open(sys.argv[1], 'x') as out:
    json.dump(config, out)
