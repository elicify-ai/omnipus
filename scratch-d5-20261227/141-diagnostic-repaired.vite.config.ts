import base from '../vite.config'

export default { ...base, test: { ...base.test, include: ['scratch-d5-20261227/141-*-observed-repaired.test.tsx'], testTimeout: 180_000 } }
