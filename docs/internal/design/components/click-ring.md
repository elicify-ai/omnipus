# ClickRing

ClickRing is a public, read-only primitive: one short ring at the spot a person clicked on a remote surface, shown the moment the click is made and before any answer from the remote side. Its first user is the live browser view, where it is the only cue that a click was taken (#2334: everything that recovers on its own shows no message).

## Contract

| Input | Meaning |
|---|---|
| `x`, `y` | CSS pixels from the top-left corner of the caller's `relative` container. Set on the element imperatively; no inline style attribute is rendered. |
| `className` | Caller classes pass through to the ring. |
| `CLICK_RING_LIFETIME_MS` | How long a caller keeps one ring mounted (600 ms), longer than the fade. |

Public exports are `ClickRing`, `CLICK_RING_LIFETIME_MS` and the type `ClickRingProps`. The ring is `aria-hidden`, has no role, is never focusable and lets pointer events pass through (`pointer-events: none`), so it cannot catch the next click. The caller renders one ring per click, keyed by that click, and removes it after the lifetime.

Colour is `--color-accent` (border); size is `--space-4`. Motion is the `ds-click-ring` keyframe (grows from 0.6 to 1.4 and fades out) over `--motion-duration-slow` with `--motion-easing-standard`, defined in both `library.css` and `globals.css`. With the reduced-motion preference the ring does not animate; it stays still until the caller removes it.

## Publication and verification

The primitive has a catalog entry, value and type barrel exports, a library CSS source line and a coverage manifest. The `Default` and `Corner` stories declare the presentation checks. Keyboard and pointer are inapplicable: there is no focus target and no hit target. The unit check names `src/components/ui/click-ring.test.tsx`, written by the feature's test author.

Manifest declarations are not execution evidence. Static Storybook, component, browser and screenshot results must be collected before the publication is reported fully verified.
