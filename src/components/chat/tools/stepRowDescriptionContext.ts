import { createContext } from 'react'

/**
 * #2313: inside an opened Step, the action's description replaces the tool name
 * on its compact line.
 *
 * It lives in its own module so a test that stubs `GenericToolCall` (58 files do)
 * still gets a real context to provide, instead of an undefined import.
 */
export const StepRowDescriptionContext = createContext<string | undefined>(undefined)
