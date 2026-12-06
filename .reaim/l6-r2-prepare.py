from pathlib import Path

base = Path('/workspace/scratch/l4-redirect-end/.reaim')
old_copy = '/tmp/l6-mutant-681876638'
new_copy = '/workspace/scratch/l6-mutant-681876638-r2'
for old_name, new_name in [
    ('l6-bind-trees.py', 'l6-r2-bind-trees.py'),
    ('l6-mutate.py', 'l6-r2-mutate.py'),
    ('l6-run-proof.sh', 'l6-r2-run-proof.sh'),
    ('l6-launch-proof.sh', 'l6-r2-launch-proof.sh'),
]:
    text = (base / old_name).read_text()
    assert old_copy in text
    text = text.replace(old_copy, new_copy)
    text = text.replace('l6-bind-trees.py', 'l6-r2-bind-trees.py')
    text = text.replace('l6-mutate.py', 'l6-r2-mutate.py')
    text = text.replace('l6-run-proof.sh', 'l6-r2-run-proof.sh')
    text = text.replace('l6-current', 'l6-r2-current').replace('l6-copy', 'l6-r2-copy')
    text = text.replace('O=$T/.reaim/out-2\n', 'O=$T/.reaim/out-2/attempt-2\n')
    target = base / new_name
    assert not target.exists(), 'Refusing to overwrite an earlier attempt: ' + str(target)
    target.write_text(text)
    print('Prepared ' + str(target))
