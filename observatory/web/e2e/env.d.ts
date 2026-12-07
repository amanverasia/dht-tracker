// playwright.config.ts reads process.env. @types/node is not a dependency,
// so declare just that much for the type-check (tsconfig.node.json).
declare const process: { env: Record<string, string | undefined> }
