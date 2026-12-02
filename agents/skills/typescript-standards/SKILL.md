---
name: typescript-standards
description: TypeScript 6 standards for implementing and reviewing TS code - one source per contract with derived types, as-const tables, no any or unchecked casts, discriminated unions with exhaustive checks, named exports, built-ins within the configured lib, no floating promises, errors with cause. Use for any .ts change or TypeScript review.
globs:
  - "web/**/*.ts"
---

# TypeScript standards (TypeScript 6)

This skill covers implementing and reviewing TypeScript in this repo, whether
Angular, NestJS, shared packages, scripts, or extensions. It is based on the
TypeScript handbook, the Google TypeScript style guide, and the
typescript-eslint strict and stylistic type-checked rule sets. Angular and Nest
have their own skills for framework rules. Read `code-reuse` before adding any
new symbol. `reference.md` has examples and the full review checklist.

## Types: one source, derive the rest

- **Each contract is declared once.** A DTO, wire type, enum, status set, or
  error code shared across layers lives in the module or package that owns the
  contract (`code-reuse/reuse-map.md`). Import it. Do not redeclare a "local
  copy" of it. A hand-written near copy of an existing type is a defect.
- **Derive types instead of writing them again:**
  - `Pick`, `Omit`, `Partial`, `Required`, `Readonly`, `Record`.
  - `ReturnType`, `Parameters`, `Awaited`.
  - Indexed access `T['field']`.
  - `(typeof VALUES)[number]` for a union from an `as const` array.
  - `keyof typeof MAP`.
  - Mapped types and template literal types when a family of keys is
    regular.
- **For a closed set of values**, keep one table and derive everything else
  from it:
  ```ts
  export const JOB_STATES = ['queued', 'running', 'done', 'failed'] as const;
  export type JobState = (typeof JOB_STATES)[number];
  export const JOB_STATE_LABEL = { queued: 'jobs.queued', running: 'jobs.running',
    done: 'jobs.done', failed: 'jobs.failed' } as const satisfies Record<JobState, string>;
  ```
  Follow the repo's existing convention for enums (see `reuse-map.md`). Never
  add a second representation (enum plus union plus string literals) of the
  same set.
- Use `satisfies` to check a literal against a type without widening it.
- Use `interface` for object shapes and `type` for unions, tuples, mapped
  types, and functions, unless the repo lint config says otherwise.
- **No `any`.** Use `unknown` and narrow it at the boundary with a reusable
  type guard or validator. No `@ts-ignore`. Use `@ts-expect-error` only with a
  reason, in tests. Do not use `as` casts or `!` to quiet the compiler. Fix
  the type, or prove the invariant with a guard. The exception is a cast at a
  validated boundary, stated next to it.
- Use discriminated unions for values with distinct states. Handle them in one
  `switch` with an exhaustive `never` check (or `@switch` in Angular 22
  templates). Do not use optional-field grab bags.
- Exported functions and public methods declare return types. Let locals
  infer.

## Code

- **Named exports only**, no `export default`. No `namespace`. No static-only
  classes as namespaces; export functions. No mutable exports (`export let`).
- **Functions are small and pure where possible.** Use an options object for
  more than about three parameters or for optional settings. Do not use
  boolean flag parameters that switch behaviour.
- `const` by default, `let` only when reassigned, never `var`. Use `readonly`
  fields, `readonly T[]`, and `Readonly<T>` for data you do not mutate. Do not
  mutate parameters.
- Use `??` and `?.`. Use `??` rather than `||` for defaults when `0`, `''`, or
  `false` are valid values.
- **Use built-ins from the configured `lib`** instead of hand-written helpers.
  Check `tsconfig` `target` and `lib` first, because not every repo is on the
  newest lib. With ES2022: `Array.prototype.at`, `Object.hasOwn`, `Error`
  `cause`, `structuredClone` (DOM or Node), `Intl.*`, `URL` and
  `URLSearchParams`, `AbortController` and `AbortSignal.timeout`. `toSorted`
  and `findLast` need ES2023, and `Object.groupBy` and `Promise.withResolvers`
  need ES2024. Do not raise `target` or `lib` as a side effect of a feature
  change.
- Do not add a dependency for a few lines of logic that a built-in or an
  existing dependency covers.

## Async and errors

- **No floating promises.** Await it, return it, or hand it to a helper that
  logs failures. Do not pass an async function where a void callback is
  expected (`forEach`, event emitters) unless its errors are handled.
- Run independent work concurrently with `Promise.all` or `allSettled`. Pass
  `AbortSignal` for cancellable work.
- `catch (err: unknown)` and narrow it. Wrap with
  `new Error('context', { cause: err })`. Convert errors to user messages, HTTP
  responses, or exit codes in one place per boundary, reusing the repo's
  mapper.
- Read `process.env` and other config once, at a configuration boundary.

## TypeScript 6 notes

- `strict` is on by default and should stay on. Do not set
  `"strict": false` or add `ignoreDeprecations` to get past an error.
- `types` defaults to `[]`. A new global type package must be added to
  `types` explicitly.
- `baseUrl`, `moduleResolution: node`/`node10`, and other legacy options are
  deprecated ahead of TypeScript 7. Do not introduce them.

## Verify

Run the repo's type-check, lint, and narrow tests (`reuse-map.md`). Then run
the clone and unused-export checks from `code-reuse`.

## Review focus

- Redeclared or near-copy types.
- Parallel enum, union, and label maps.
- `any`, casts, or `!` hiding a real type problem.
- Floating promises.
- `||` used for defaults.
- Boolean flag parameters.
- Default exports.
- Hand-written helpers that duplicate built-ins or repo utilities.
- Mutable shared state.

The full checklist is in `reference.md`.
