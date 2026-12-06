from pathlib import Path

path = Path('/workspace/scratch/l6-mutant-681876638-r2/pkg/agent/stop_redirect_turn_end.go')
source = path.read_text()
before = '\tredirectStoppedBeforeRunLine  = "Stopped. Your instruction was not run."'
after = '\tredirectStoppedBeforeRunLine  = "Stopped. Your instruction was run."'
assert source.count(before) == 1, 'M-L6: expected exactly one production L-6 constant'
path.write_text(source.replace(before, after, 1))
print('M-L6 applied only in isolated clone: production notice changed from "not run" to "run"; test oracle unchanged')
