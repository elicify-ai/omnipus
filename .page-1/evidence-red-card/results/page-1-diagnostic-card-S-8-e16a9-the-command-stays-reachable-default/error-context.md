# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: page-1-diagnostic-card.spec.ts >> S-83 375x812 finger brings the last target and whole note into view and the command stays reachable
- Location: tests/e2e/page-1-diagnostic-card.spec.ts:532:3

# Error details

```
Error: S-83 375x812 finger must bring the last target into view in auto-escalation-explanation

expect(received).toBe(expected) // Object.is equality

Expected: true
Received: false
```

# Test source

```ts
  567 |         expect(
  568 |           await buttonVisible(page, 'Approve Once'),
  569 |           `S-83 must show the Approve Once button in tool-approval-panel when the card opens at ${width}x${height}`,
  570 |         ).toBe(true)
  571 |         expect(
  572 |           await buttonVisible(page, 'Deny'),
  573 |           `S-83 must show the Deny button in tool-approval-panel when the card opens at ${width}x${height}`,
  574 |         ).toBe(true)
  575 |         expect(
  576 |           await buttonVisible(page, 'Cancel'),
  577 |           `S-83 must show the Cancel button in tool-approval-panel when the card opens at ${width}x${height}`,
  578 |         ).toBe(true)
  579 |       }
  580 |       const firstCommand = () => textVisible(page, COMMAND, FIRST_COMMAND)
  581 |       const commandEnd = () => textVisible(page, COMMAND, COMMAND_END)
  582 |       const lastTarget = () => textVisible(page, WARNING, LAST_TARGET)
  583 |       const lastNote = () => textVisible(page, WARNING, LAST_NOTE_LINE)
  584 |       const lastPart = () => textVisible(page, LAST_SEGMENT, COMMAND_END)
  585 |       const argumentsReady = () => argumentsBoxUsable(page)
  586 |       const argumentsEnd = () => argumentsEndVisible(page)
  587 | 
  588 |       // Precondition from the row: at the start the last target is not visible.
  589 |       expect(
  590 |         await lastTarget(),
  591 |         'S-83 precondition: the last target must start out of view',
  592 |       ).toBe(false)
  593 | 
  594 |       if (way === 'wheel') {
  595 |         await scrollElementWithWheel(page, COMMAND, commandEnd, 60, 40)
  596 |         expect(
  597 |           await commandEnd(),
  598 |           `S-83 ${width}x${height} wheel must bring the end of the command into view in tool-approval-command`,
  599 |         ).toBe(true)
  600 |         await scrollElementWithWheel(page, COMMAND, firstCommand, -80, 40)
  601 |         expect(
  602 |           await firstCommand(),
  603 |           `S-83 ${width}x${height} wheel must bring the start of the command back into view in tool-approval-command`,
  604 |         ).toBe(true)
  605 |         await scrollWithWheel(page, lastTarget, 90)
  606 |         expect(
  607 |           await lastTarget(),
  608 |           `S-83 ${width}x${height} wheel must bring the last target into view in auto-escalation-explanation`,
  609 |         ).toBe(true)
  610 |         await scrollWithWheel(page, lastNote, 90)
  611 |         expect(
  612 |           await lastNote(),
  613 |           `S-83 ${width}x${height} wheel must bring the last note line into view in auto-escalation-explanation`,
  614 |         ).toBe(true)
  615 |         await scrollWithWheel(page, lastPart, 90, 50)
  616 |         expect(
  617 |           await lastPart(),
  618 |           `S-83 ${width}x${height} wheel must bring the last command part into view in command-segment-2`,
  619 |         ).toBe(true)
  620 |         await scrollWithWheel(page, argumentsReady, 90, 50)
  621 |         expect(
  622 |           await argumentsReady(),
  623 |           `S-83 ${width}x${height} wheel must bring the Arguments box into view in tool-approval-details`,
  624 |         ).toBe(true)
  625 |         await scrollArgumentsWithWheel(page, argumentsEnd)
  626 |         expect(
  627 |           await argumentsEnd(),
  628 |           `S-83 ${width}x${height} wheel must bring the end of the Arguments text into view in tool-approval-details`,
  629 |         ).toBe(true)
  630 |         await scrollWithWheel(page, firstCommand, -120, 60)
  631 |         expect(
  632 |           await firstCommand(),
  633 |           `S-83 ${width}x${height} wheel must bring the start of the command back into view at the end`,
  634 |         ).toBe(true)
  635 |       } else if (way === 'finger') {
  636 |         await scrollElementWithFinger(page, context, COMMAND, commandEnd, false, 40)
  637 |         expect(
  638 |           await commandEnd(),
  639 |           `S-83 ${width}x${height} finger must bring the end of the command into view in tool-approval-command`,
  640 |         ).toBe(true)
  641 |         await scrollElementWithFinger(page, context, COMMAND, firstCommand, true, 40)
  642 |         expect(
  643 |           await firstCommand(),
  644 |           `S-83 ${width}x${height} finger must bring the start of the command back into view in tool-approval-command`,
  645 |         ).toBe(true)
  646 |         await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-before.png`})
  647 |         const measure = () => page.evaluate(({PANEL, DETAILS}) => {
  648 |           const panel = document.querySelector(PANEL)!
  649 |           const details = document.querySelector(DETAILS)!
  650 |           const p = panel.getBoundingClientRect()
  651 |           const d = details.getBoundingClientRect()
  652 |           const y = Math.min(p.bottom - 20, innerHeight - 20)
  653 |           const x = p.left + p.width / 2
  654 |           const hit = document.elementFromPoint(x, y)
  655 |           return { touch: navigator.maxTouchPoints, panel: [p.top,p.bottom,panel.scrollTop,panel.scrollHeight,panel.clientHeight],
  656 |             details: [d.top,d.bottom,details.scrollTop,details.scrollHeight,details.clientHeight],
  657 |             oldStart: {x,y,hit:hit?.tagName, text:hit?.textContent?.trim().slice(0,90), insideDetails:details.contains(hit)} }
  658 |         }, {PANEL, DETAILS})
  659 |         console.log('CARD-BEFORE', JSON.stringify(await measure()))
  660 |         await scrollWithFinger(page, context, lastTarget, false)
  661 |         console.log('CARD-ORIGINAL-AFTER', JSON.stringify(await measure()), 'lastTarget', await lastTarget())
  662 |         await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-old-swipe.png`})
  663 |         try {
  664 |         expect(
  665 |           await lastTarget(),
  666 |           `S-83 ${width}x${height} finger must bring the last target into view in auto-escalation-explanation`,
> 667 |         ).toBe(true)
      |           ^ Error: S-83 375x812 finger must bring the last target into view in auto-escalation-explanation
  668 |         } finally {
  669 |           if (!(await lastTarget())) {
  670 |             const cdp = await context.newCDPSession(page)
  671 |             const d = await page.locator(DETAILS).boundingBox()
  672 |             if (!d) throw new Error('details not rendered')
  673 |             for (let i = 0; i < 12 && !(await lastNote()); i++) {
  674 |               await swipe(cdp, d.x + 8, d.y + d.height - 12, -110)
  675 |               await page.waitForTimeout(140)
  676 |               if (await lastTarget() && !(await lastNote())) {
  677 |                 await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-last-target.png`})
  678 |               }
  679 |             }
  680 |             console.log('CARD-DETAILS-SWIPE', JSON.stringify(await measure()), 'lastTarget', await lastTarget(), 'lastNote', await lastNote())
  681 |             await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-details-swipe.png`})
  682 |           }
  683 |         }
  684 |         await scrollWithFinger(page, context, lastNote, false)
  685 |         expect(
  686 |           await lastNote(),
  687 |           `S-83 ${width}x${height} finger must bring the last note line into view in auto-escalation-explanation`,
  688 |         ).toBe(true)
  689 |         await scrollWithFinger(page, context, lastPart, false, 40)
  690 |         expect(
  691 |           await lastPart(),
  692 |           `S-83 ${width}x${height} finger must bring the last command part into view in command-segment-2`,
  693 |         ).toBe(true)
  694 |         await scrollWithFinger(page, context, argumentsReady, false, 40)
  695 |         expect(
  696 |           await argumentsReady(),
  697 |           `S-83 ${width}x${height} finger must bring the Arguments box into view in tool-approval-details`,
  698 |         ).toBe(true)
  699 |         await scrollArgumentsWithFinger(page, context, argumentsEnd)
  700 |         expect(
  701 |           await argumentsEnd(),
  702 |           `S-83 ${width}x${height} finger must bring the end of the Arguments text into view in tool-approval-details`,
  703 |         ).toBe(true)
  704 |         await scrollWithFinger(page, context, firstCommand, true, 60)
  705 |         expect(
  706 |           await firstCommand(),
  707 |           `S-83 ${width}x${height} finger must bring the start of the command back into view at the end`,
  708 |         ).toBe(true)
  709 |       } else {
  710 |         expect(
  711 |           await focusCommandWithTab(page),
  712 |           `S-83 ${width}x${height} keyboard must reach tool-approval-command with Tab`,
  713 |         ).toBe(true)
  714 |         await page.keyboard.press('End')
  715 |         await page.waitForTimeout(150)
  716 |         for (let i = 0; i < 40 && !(await commandEnd()); i++) {
  717 |           await page.keyboard.press('ArrowDown')
  718 |           await page.waitForTimeout(20)
  719 |         }
  720 |         expect(
  721 |           await commandEnd(),
  722 |           `S-83 ${width}x${height} keyboard must bring the end of the command into view in tool-approval-command`,
  723 |         ).toBe(true)
  724 |         for (let i = 0; i < 140 && !(await lastTarget()); i++) {
  725 |           await page.keyboard.press('ArrowDown')
  726 |           await page.waitForTimeout(20)
  727 |         }
  728 |         expect(
  729 |           await lastTarget(),
  730 |           `S-83 ${width}x${height} keyboard must bring the last target into view in auto-escalation-explanation`,
  731 |         ).toBe(true)
  732 |         for (let i = 0; i < 40 && !(await lastNote()); i++) {
  733 |           await page.keyboard.press('ArrowDown')
  734 |           await page.waitForTimeout(20)
  735 |         }
  736 |         expect(
  737 |           await lastNote(),
  738 |           `S-83 ${width}x${height} keyboard must bring the last note line into view in auto-escalation-explanation`,
  739 |         ).toBe(true)
  740 |         for (let i = 0; i < 60 && !(await lastPart()); i++) {
  741 |           await page.keyboard.press('ArrowDown')
  742 |           await page.waitForTimeout(20)
  743 |         }
  744 |         expect(
  745 |           await lastPart(),
  746 |           `S-83 ${width}x${height} keyboard must bring the last command part into view in command-segment-2`,
  747 |         ).toBe(true)
  748 |         for (let i = 0; i < 60 && !(await argumentsReady()); i++) {
  749 |           await page.keyboard.press('ArrowDown')
  750 |           await page.waitForTimeout(20)
  751 |         }
  752 |         expect(
  753 |           await argumentsReady(),
  754 |           `S-83 ${width}x${height} keyboard must bring the Arguments box into view in tool-approval-details`,
  755 |         ).toBe(true)
  756 |         expect(
  757 |           await focusArgumentsPreWithTab(page),
  758 |           `S-83 ${width}x${height} keyboard must reach the Arguments box with Tab`,
  759 |         ).toBe(true)
  760 |         await page.keyboard.press('End')
  761 |         await page.waitForTimeout(150)
  762 |         for (let i = 0; i < 80 && !(await argumentsEnd()); i++) {
  763 |           await page.keyboard.press('ArrowDown')
  764 |           await page.waitForTimeout(20)
  765 |         }
  766 |         expect(
  767 |           await argumentsEnd(),
```