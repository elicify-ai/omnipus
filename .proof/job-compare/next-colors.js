// Decode fixture-only pixels; synthetic targets occupy disjoint color region.
function nextColor(r,g,b) {
  if (b>r+80&&b>g+80) return 'B';
  if (r>180&&g>140&&b<80&&r-g<90) return 'C';
  if (r>140&&b>140&&g<85&&Math.abs(r-b)<90) return 'D';
  if ((g>r+80&&g>b+80)||[r,g,b].every(c=>Math.abs(c-34)<14)) return 'A';
  return 'other';
}
