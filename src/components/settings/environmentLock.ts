/** The line under a setting that an environment variable sets (the setting is shown locked). */
export function setByEnvironmentText(variable: string): string {
  return `Set by the ${variable} environment variable, which outranks this setting. To change it, change or remove ${variable} and restart Omnipus.`
}
