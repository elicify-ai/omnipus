from pathlib import Path
import sys

kind, source = sys.argv[1:]
src = Path(source)
text = src.read_text()

def insert(old, new):
    global text
    assert text.count(old) == 1, old
    text = text.replace(old, new)

if kind == 'card':
    insert("        await scrollWithFinger(page, context, lastTarget, false)", '''        await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-before.png`})
        const measure = () => page.evaluate(({PANEL, DETAILS}) => {
          const panel = document.querySelector(PANEL)!
          const details = document.querySelector(DETAILS)!
          const p = panel.getBoundingClientRect()
          const d = details.getBoundingClientRect()
          const y = Math.min(p.bottom - 20, innerHeight - 20)
          const x = p.left + p.width / 2
          const hit = document.elementFromPoint(x, y)
          return { touch: navigator.maxTouchPoints, panel: [p.top,p.bottom,panel.scrollTop,panel.scrollHeight,panel.clientHeight],
            details: [d.top,d.bottom,details.scrollTop,details.scrollHeight,details.clientHeight],
            oldStart: {x,y,hit:hit?.tagName, text:hit?.textContent?.trim().slice(0,90), insideDetails:details.contains(hit)} }
        }, {PANEL, DETAILS})
        console.log('CARD-BEFORE', JSON.stringify(await measure()))
        await scrollWithFinger(page, context, lastTarget, false)
        console.log('CARD-ORIGINAL-AFTER', JSON.stringify(await measure()), 'lastTarget', await lastTarget())
        await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-old-swipe.png`})
        try {''')
    insert('''        await scrollWithFinger(page, context, lastNote, false)''', '''        } finally {
          if (!(await lastTarget())) {
            const cdp = await context.newCDPSession(page)
            const d = await page.locator(DETAILS).boundingBox()
            if (!d) throw new Error('details not rendered')
            for (let i = 0; i < 12 && !(await lastNote()); i++) {
              await swipe(cdp, d.x + 8, d.y + d.height - 12, -110)
              await page.waitForTimeout(140)
              if (await lastTarget() && !(await lastNote())) {
                await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-last-target.png`})
              }
            }
            console.log('CARD-DETAILS-SWIPE', JSON.stringify(await measure()), 'lastTarget', await lastTarget(), 'lastNote', await lastNote())
            await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-details-swipe.png`})
          }
        }
        await scrollWithFinger(page, context, lastNote, false)''')
else:
    insert('''    await page.goto(`${gw.baseURL}/#/workspaces/${workspace.id}/board`);''', '''    const messages: Array<{type: string; text: string}> = [];
    page.on('console', m => messages.push({type: m.type(), text: m.text()}));
    page.on('pageerror', e => messages.push({type: 'pageerror', text: e.message}));
    await page.goto(`${gw.baseURL}/#/workspaces/${workspace.id}/board`);
    await page.getByRole('complementary', { name: 'Tasks' }).waitFor();
    const state = await page.evaluate(async () => {
      const response = await fetch('/api/v1/state');
      const body = await response.json();
      return { status: response.status, signedIn: body.signed_in };
    });
    console.log('TASK-AT-MENU', JSON.stringify({state, showSidebar: await page.getByRole('button', {name:'Show sidebar'}).count(),
      userMenu: await page.getByRole('button', {name:'Open user menu'}).count(), dialogs: await page.getByRole('dialog').count(),
      hash: await page.evaluate(() => location.hash), messages}));
    await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-board-before.png`});''')
dest = src.with_name(f'page-1-diagnostic-{kind}.spec.ts')
with dest.open('x') as out:
    out.write(text)
print(dest)
