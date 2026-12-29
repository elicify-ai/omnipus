"""Change only the sound gate, in a disposable hosted checkout copy."""
from pathlib import Path
import sys


def plant(path, delay):
    if delay not in (100, 150):
        raise ValueError('only the two requested plant durations are supported')
    text = path.read_text()
    replacements = {
        'import "sync"': 'import (\n\t"fmt"\n\t"sync"\n\t"time"\n)',
        '\tpicture string // the tab of the last whole picture sent\n':
            '\tpicture         string // the tab of the last whole picture sent\n'
            '\tpreviousPicture string\n'
            '\tpictureChanged  time.Time\n',
        '\tg.picture = targetID\n':
            '\tif targetID != "" && g.picture != targetID {\n'
            '\t\tg.previousPicture = g.picture\n'
            '\t\tg.pictureChanged = time.Now()\n'
            '\t}\n'
            '\tg.picture = targetID\n',
        '\treturn g.picture == targetID && (g.shown == "" || g.shown == targetID)\n':
            '\tif g.shown != "" && targetID != g.shown {\n'
            '\t\tif targetID == g.picture {\n'
            '\t\t\treturn true\n'
            '\t\t}\n'
            '\t\tage := time.Since(g.pictureChanged)\n'
            f'\t\tif g.picture == g.shown && targetID == g.previousPicture && age < {delay}*time.Millisecond {{\n'
            '\t\t\tfmt.Printf("SOUND_PLANT old audio admitted %.3f ms after relay picture\\n", float64(age)/float64(time.Millisecond))\n'
            '\t\t\treturn true\n'
            '\t\t}\n'
            '\t}\n'
            '\treturn g.picture == targetID && (g.shown == "" || g.shown == targetID)\n',
    }
    for old, new in replacements.items():
        if text.count(old) != 1:
            raise ValueError(f'expected unique unchanged gate anchor: {old!r}')
        text = text.replace(old, new)
    path.write_text(text)


if __name__ == '__main__':
    plant(Path(sys.argv[1]), int(sys.argv[2]))
