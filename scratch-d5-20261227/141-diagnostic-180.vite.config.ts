import base from './141-diagnostic.vite.config'

export default { ...base, test: { ...base.test, testTimeout: 180_000 } }
