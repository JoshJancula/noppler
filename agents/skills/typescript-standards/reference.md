# TypeScript standards reference

## Deriving instead of redeclaring

```ts
// Source of truth
export interface Job { id: string; state: JobState; createdAt: string; size: number; owner: User }

// Derived views: no second hand-written copy
export type JobSummary = Pick<Job, 'id' | 'state'>;
export type JobPatch = Partial<Omit<Job, 'id' | 'owner'>>;
type JobFetcher = typeof fetchJob;
type FetchedJob = Awaited<ReturnType<JobFetcher>>;
type Owner = Job['owner'];
```

Drift signals:

- Two interfaces with mostly the same fields and different names, for example
  `JobDto` in the API layer and `JobView` in the UI.
- A field renamed in one copy only.
- A string union in the UI that mirrors a backend enum.

Fix: import the contract, or derive a type from it.

## Exhaustive handling once

```ts
function label(s: JobState): string {
  switch (s) {
    case 'queued': return 'jobs.queued';
    case 'running': return 'jobs.running';
    case 'done': return 'jobs.done';
    case 'failed': return 'jobs.failed';
    default: { const unreachable: never = s; return unreachable; }
  }
}
```

If two or more places switch over the same union, use one table
(`as const satisfies Record<JobState, ...>`) instead.

## Narrowing untrusted data

Write one guard or validator per external shape, and keep it next to the
contract:

```ts
export function isJob(v: unknown): v is Job {
  return typeof v === 'object' && v !== null && 'id' in v && typeof v.id === 'string';
}
```

Use the validation library the repo already uses at that boundary (for
example class-validator DTOs or a Standard Schema library). Do not add a
second one.

## Built-ins by lib level

| Need | Built-in | lib |
|------|----------|-----|
| Last element | `arr.at(-1)` | ES2022 |
| Own property check | `Object.hasOwn(o, k)` | ES2022 |
| Error wrapping | `new Error(msg, { cause })` | ES2022 |
| Deep clone | `structuredClone(v)` | DOM / Node types |
| Formatting numbers, bytes, dates, plurals, relative time | `Intl.NumberFormat`, `Intl.DateTimeFormat`, `Intl.PluralRules`, `Intl.RelativeTimeFormat` | ES2020+ |
| URL and query building | `new URL()`, `URLSearchParams` | DOM / Node |
| Timeouts and cancel | `AbortSignal.timeout(ms)`, `AbortSignal.any([...])` | DOM / Node types |
| Non-mutating sort or reverse | `toSorted`, `toReversed`, `with`, `findLast` | ES2023 |
| Group by | `Object.groupBy`, `Map.groupBy` | ES2024 |
| Deferred promise | `Promise.withResolvers()` | ES2024 |
| Set algebra | `union`, `intersection`, `difference` | ES2025 (esnext) |

## typescript-eslint rules that encode these standards

The strict-type-checked and stylistic-type-checked configs include:

- `no-floating-promises`
- `no-misused-promises`
- `await-thenable`
- `no-unnecessary-condition`
- `no-unnecessary-type-assertion`
- `no-unsafe-*` (`any` flowing through)
- `switch-exhaustiveness-check`
- `prefer-nullish-coalescing`
- `prefer-optional-chain`
- `consistent-type-definitions`
- `consistent-type-imports`
- `no-unused-vars`
- `no-explicit-any`
- `no-non-null-assertion`
- `restrict-template-expressions`
- `only-throw-error`

When reviewing, apply these rules by reading the code, whether or not the repo
enables them. Do not change the lint config in a feature change.

## Review checklist

Types:

- [ ] No redeclared or near-copy types. Shared contracts are imported, and views are derived.
- [ ] One representation per closed value set. Labels and colours come from one table.
- [ ] No `any`, `as` to silence errors, `!`, or `@ts-ignore`. `unknown` is narrowed by a reusable guard at the boundary.
- [ ] Discriminated unions with exhaustive handling, in one place.
- [ ] Exported functions have return types.

Code:

- [ ] Named exports only. No namespaces, static-only classes, or `export let`.
- [ ] No boolean flag parameters. Options objects for long or optional parameter lists.
- [ ] `readonly` and `const` where values are not reassigned. Parameters are not mutated.
- [ ] `??` rather than `||` for defaults. `?.` rather than manual chains.
- [ ] Built-ins (within the configured lib) are used rather than hand-written helpers. No new dependency for trivial logic.

Async:

- [ ] No floating promises or async callbacks in void positions.
- [ ] Independent work runs concurrently. Cancellable work takes an `AbortSignal`.
- [ ] Errors are caught as `unknown`, wrapped with `cause`, and mapped at one boundary.

Tests:

- [ ] Outcomes are asserted through the public API.
- [ ] Shared fakes and fixtures are reused from the repo's testing helpers.
