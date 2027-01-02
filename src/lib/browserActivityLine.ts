// What a browser tool was asked to do, in everyday words, for its line in the
// chat (#2306). It names the action, never the outcome: the same line stands
// beside "Running", "Done" and "Failed". Typed text, a chosen option, a code, a
// script, a file name and the part of an address behind ? or # never go in.
type Args = Record<string, unknown>

const LONGEST = 60
const filled = (value: unknown): value is string => typeof value === 'string' && value.trim() !== ''

/** The visible words or the name the agent looked for; a selector says nothing to a person. */
function element(found: unknown[], otherwise = 'an element'): string {
  const words = found.find(filled)?.trim()
  if (!words) return otherwise
  return `"${words.length > LONGEST ? `${words.slice(0, LONGEST)}…` : words}"`
}

function address(url: string): string {
  try {
    const { hostname, pathname } = new URL(url)
    return hostname + (pathname === '/' ? '' : pathname)
  } catch {
    return 'an address'
  }
}

function navigate(args: Args): string {
  if (filled(args.url)) return `Open ${address(args.url)}`
  if (filled(args.action)) return args.action === 'back' ? 'Go back' : 'Go forward'
  if (Array.isArray(args.answers)) return args.answers.length > 0 ? 'Use imitated answers' : 'Stop imitated answers'
  const view = args.view as Args | undefined
  if (!view) return 'Open a page'
  if (view.off === true) return 'Normal screen size'
  const size = { phone: 'Phone size', tablet: 'Tablet size', desktop: 'Desktop size' }[String(view.preset)]
  return size ?? 'Other screen size'
}

function click(args: Args): string {
  const what = element([args.text, args.name], typeof args.x === 'number' ? 'a point on the page' : undefined)
  if (args.drag_to) return `Drag ${what}`
  if (args.button === 'right') return `Right-click ${what}`
  return `${args.count === 2 ? 'Double-click' : 'Click'} ${what}`
}

// Here text is what is typed, so only the name of the field counts.
function type(args: Args): string {
  if (filled(args.ask_person)) return 'Ask for the code on a card'
  if (filled(args.saved_login)) return 'Fill in the saved login'
  if (Array.isArray(args.fields)) return args.fields.length === 1 ? 'Fill in a field' : `Fill in ${args.fields.length} fields`
  return `Fill in ${element([args.name], 'a field')}`
}

function picture(args: Args): string {
  if (filled(args.record)) return args.record === 'stop' ? 'Stop recording' : 'Start recording'
  if (args.format === 'pdf') return 'Save as PDF'
  if (args.area === 'view') return 'Picture of the visible part'
  return args.area === 'element' ? 'Picture of one element' : 'Picture of the whole page'
}

function read(args: Args): string {
  if (args.source === 'messages') return "Read the page's messages"
  if (args.source === 'network') return "Read the page's network requests"
  if (filled(args.find)) return 'Search the page'
  return `Read ${element([args.text, args.name], filled(args.selector) || filled(args.role) ? undefined : 'the page')}`
}

function wait(args: Args): string {
  if (filled(args.ask_person)) return 'Ask on a card and wait'
  if (args.state === 'download') return 'Wait for the download'
  const what = element([args.text, args.name])
  return args.state === 'gone' ? `Wait until ${what} is gone` : `Wait for ${what}`
}

function hover(args: Args): string {
  const what = element([args.text, args.name])
  if (!filled(args.scroll)) return `Point at ${what}`
  if (args.scroll === 'into_view') return `Scroll to ${what}`
  return args.scroll === 'top' || args.scroll === 'bottom' ? `Scroll to the ${args.scroll}` : `Scroll ${args.scroll}`
}

const SIGN_INS: Record<string, string> = {
  save: 'Save the sign-in', load: 'Load a saved sign-in', list: 'List the saved sign-ins',
  clear: 'Sign out of the website', delete: 'Delete a saved sign-in',
}

const LINES: Record<string, (args: Args) => string | undefined> = {
  navigate, click, type, wait, hover,
  screenshot: picture,
  get_text: read,
  evaluate: () => 'Script',
  // One character alone can be part of a password.
  press_key: ({ key }) => (filled(key) && key.length > 1 ? `Press ${key}` : 'Press a key'),
  select_option: ({ text, name }) => `Choose in ${element([text, name], 'a list')}`,
  upload_file: () => 'Upload a file',
  open_tab: () => 'Open a new tab',
  switch_tab: () => 'Switch to another tab',
  close_tab: () => 'Close a tab',
  list_tabs: () => 'List the open tabs',
  snapshot: ({ find }) => (filled(find) ? 'Search the page' : 'Look at the page'),
  steps: ({ steps }) => (Array.isArray(steps) && steps.length > 1 ? `Carry out ${steps.length} steps` : 'Carry out a step'),
  handle_dialog: ({ accept }) => `${accept === true ? 'Confirm' : 'Dismiss'} the page's message`,
  handover: () => 'Ask for your help in the browser',
  login: ({ action }) => SIGN_INS[String(action)],
}

/** The line for a browser tool; undefined for every other tool. */
export function browserActivityLine(tool: string, args: unknown): string | undefined {
  const kind = tool.replace(/^browser_/, '')
  if (kind === tool || !Object.hasOwn(LINES, kind)) return undefined
  return LINES[kind]((args && typeof args === 'object' ? args : {}) as Args)
}
