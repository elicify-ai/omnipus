import base from "../playwright.config";
const {globalSetup, globalTeardown, ...suite} = base;
const project = suite.projects!.find(p => p.name === "default")!;
export default {...suite, testDir: "../tests/e2e", outputDir: `${process.env.PAGE1_EVIDENCE}/results`, retries: 0, reporter: "list", projects: [project], use: {...suite.use, storageState: {cookies: [], origins: []}, trace: "off", screenshot: "off", video: "off"}};
