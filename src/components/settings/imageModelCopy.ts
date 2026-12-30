// Every text of the "Image model" card (spec create-and-change-images,
// "Error lines", table "Settings card"). The spec fixes the wording.

export const IMAGE_MODEL_TITLE = 'Image model'
export const IMAGE_MODEL_NOT_CHOSEN = "Not chosen. Agents can't make pictures yet."
export const IMAGE_MODEL_UNUSABLE = "Can't be used any more. Choose another image model."
export const IMAGE_MODEL_NOT_CHECKED = 'Not checked'
export const IMAGE_MODEL_CREATES_AND_CHANGES = 'Can create and change pictures'
export const IMAGE_MODEL_CREATES = 'Can create pictures'
export const IMAGE_MODEL_DATA_NOTE = 'Your descriptions and starting pictures are sent to this provider.'
export const IMAGE_MODEL_DATA_NOTE_UNSET = 'Your descriptions and starting pictures are sent to the provider you choose.'

/** The list tells connections apart by these names; elsewhere the short one is used. */
const SHORT_PROVIDER_NAMES: Partial<Record<string, string>> = {
  'openai-chatgpt': 'ChatGPT',
  minimax: 'MiniMax',
  'minimax-coding-plan': 'MiniMax',
}
export const imageModelProviderName = (id: string, listName: string) => SHORT_PROVIDER_NAMES[id] ?? listName

export const imageModelSignedOut = (provider: string) =>
  `${provider} is signed out. Sign in again, or choose another image model.`
export const imageModelNotInList = (provider: string) => `Not in ${provider}'s list. It may not work.`
export const imageModelListFailed = (provider: string) =>
  `Could not load ${provider}'s list. Enter a model id instead.`

/** The card's own read failed, which is not the same as "Not chosen". */
export const IMAGE_MODEL_READ_FAILED = 'Could not load the image model.'
/** The request for all lists failed, so no provider can be offered. */
export const IMAGE_MODELS_READ_FAILED = 'Could not load the image models.'
export const IMAGE_MODELS_NONE_CONNECTED = 'No connected provider can make pictures. Connect one first.'

/** Notes at the end of a row in the list of models. */
export const IMAGE_MODEL_NOTE_CREATE_AND_CHANGE = 'create and change'
export const IMAGE_MODEL_NOTE_CREATE = 'create'
