// How Usage writes the number of pictures of a row (FR-41).

/** Shown instead of a token count when pictures were made and no tokens were reported. */
export const TOKENS_NOT_REPORTED = 'tokens not reported'

const COUNT_FORMAT = new Intl.NumberFormat('en-US')

/** "1 picture", "3 pictures", "1,200 pictures". */
export function formatPictures(n: number): string {
  return `${COUNT_FORMAT.format(n)} ${n === 1 ? 'picture' : 'pictures'}`
}
