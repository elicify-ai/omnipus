/** Existing FR-070 measurement, evaluated in the browser without external state. */
export function measureFr070TouchTargets(root: Element) {
  const controls = [...root.querySelectorAll<HTMLElement>(
    'button, a[href], input:not([type="hidden"]), select, textarea, summary, [role="switch"], [role="combobox"], [role="checkbox"], [role="radio"], [role="option"], [role="tab"], [role="slider"], [tabindex]:not([tabindex="-1"])',
  )].filter((element) => element.checkVisibility() && !element.closest('[inert]'));
  return controls.map((element) => {
    const rect = element.getBoundingClientRect();
    const before = getComputedStyle(element, '::before');
    const activeHitLayer = element.hasAttribute('data-ds-action') && !['none', 'normal'].includes(before.content)
      && before.position === 'absolute' && before.pointerEvents !== 'none';
    return { name: element.getAttribute('aria-label') ?? element.textContent?.trim() ?? element.tagName,
      width: activeHitLayer ? Math.max(rect.width, Number.parseFloat(before.width) || 0) : rect.width,
      height: activeHitLayer ? Math.max(rect.height, Number.parseFloat(before.height) || 0) : rect.height };
  });
}
