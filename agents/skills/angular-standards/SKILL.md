---
name: angular-standards
description: Angular 22 standards for implementing and reviewing UI code - zoneless and OnPush-by-default reactivity with signal, computed and linkedSignal, resource and httpResource, Signal Forms with reusable schemas, inject(), built-in control flow, host metadata, and choosing the right reuse building block (component, directive, hostDirectives, pipe, service, inject function). Use for any Angular component, directive, pipe, service, template or style change or review.
globs:
  - "web/src/**/*.ts"
  - "web/src/**/*.html"
  - "web/src/**/*.scss"
---

# Angular standards (Angular 22)

This skill covers implementing and reviewing Angular code in this repo. It is
based on the angular.dev style guide and guides for signals, Signal Forms,
resources, zoneless change detection, and directive composition, plus the v22
release changes. Use it together with `typescript-standards`, and read
`code-reuse` before adding any component, directive, pipe, or service.
Repo-specific UI rules (design tokens, i18n, component libraries, test
placement) come from the repo's own UI skill and take precedence where they
are stricter. `reference.md` has the building-block guide, examples, and the
full checklist.

## Runtime model you must code for

- **Zoneless.** Zoneless is the default since v21, and these apps do not load
  zone.js. Change detection runs only after a signal read in a template
  changes, a template or host listener fires, `markForCheck` is called, the
  `async` pipe emits, or `ComponentRef.setInput` is called. Assigning a plain
  field after `await` or inside `subscribe` does not update the view. Hold
  view state in signals.
- **OnPush is the default for components in v22.** The old default is now
  `ChangeDetectionStrategy.Eager`. Do not add `Eager`, and do not add a
  redundant `OnPush` to new components.
- **Standalone is the default.** Do not write `standalone: true` and do not
  create NgModules.
- `NgZone.onStable` and `onMicrotaskEmpty` never fire. Use `afterNextRender`
  or `afterEveryRender` for DOM work, and `PendingTasks` when SSR must wait.

## Signals and reactivity

- State: `signal()`. Derived state: `computed()`. State that resets when a
  source changes but stays writable: `linkedSignal()`.
- **`effect()` is only for side effects into non-signal APIs** (DOM, storage,
  logging, third-party widgets). Never use it to copy one signal into another;
  use `computed` or `linkedSignal`.
- Component API: `input()`, `input.required()`, `model()`, `output()`, and
  signal queries `viewChild()` / `contentChild()`. Do not use decorator
  `@Input`/`@Output`/`@ViewChild` in new code. When you edit a component,
  migrate the members you touch.
- **Async reads.** Use `resource()`, `rxResource()`, or
  `httpResource(() => url)` (stable in v22). It handles loading, error, and
  stale-request cancellation, which removes hand-written loading flags and
  subscriptions. `httpResource` is for reads. Mutations go through
  `HttpClient` in a service. Use `chain()` in `params` for dependent
  resources.
- **RxJS at the edges only.** Convert with `toSignal` / `toObservable`. Any
  remaining manual `subscribe` uses `takeUntilDestroyed()`. Do not nest
  subscriptions.

## Components, templates, DI

- Components handle presentation and user intent only. Data access, caching,
  mapping, validation rules, and cross-component state belong in services or
  plain functions. Put Angular members (injections, inputs, outputs, queries)
  first.
- Use `inject()`, not constructor injection. Make template-only members
  `protected`. Make `input`/`model`/`output`/query members `readonly`. Name
  handlers for what they do (`saveDraft()`, not `onClick()`).
- **Templates.**
  - Use `@if` / `@for` (with `track` on a stable id) / `@switch` / `@let` /
    `@defer`.
  - Prefer `[class.x]` / `[style.x]` to `ngClass` / `ngStyle`.
  - Keep expressions simple. Move logic into `computed()`.
  - Do not call non-signal methods in bindings.
  - Repeated formatting belongs in a pure pipe.
- Use the `host: {}` metadata object rather than `@HostBinding` and
  `@HostListener` in new code.
- **Routing.**
  - Lazy-load with `loadComponent` / `loadChildren`.
  - Use functional guards and resolvers.
  - Bind route params as inputs (`withComponentInputBinding`) where the app
    enables it. Do not hand-subscribe to `ActivatedRoute`.
- **Forms.**
  - New forms use Signal Forms (stable in v22, `@angular/forms/signals`):
    `form(model, schema)`, the `[formField]` directive (`FormField`), and
    `[formRoot]` (`FormRoot`) with `submission`.
  - Validators: `required`, `email`, `min`, `max`, `minLength`, `maxLength`,
    `pattern`, `minDate`, `maxDate`, `validate`, `validateHttp`.
  - Reuse validation by defining it once with `schema()` and applying it with
    `apply()` / `applyEach()`.
  - Custom controls implement `FormValueControl<T>` (a `value = model<T>()`)
    or `FormCheckboxControl`.
  - Do not rewrite working reactive forms unless the task touches them.
  - Reactive forms do not trigger change detection when zoneless, so bridge
    them through signals.

## Reuse in Angular (pick the smallest building block)

| Repeated thing | Building block |
|----------------|----------------|
| Markup plus presentation logic | Presentational component (signal inputs and outputs, content projection) |
| Customisable region of a shared component | `<ng-content select>` or an `ng-template` input with `ngTemplateOutlet` |
| Behaviour or attributes on host elements | Attribute directive. Compose into components with `hostDirectives` |
| Value formatting in templates | Pure pipe |
| Stateful logic, data access, cross-component state | Service (`providedIn: 'root'`, or provided at a route or component for scoped state) |
| Injection-context setup repeated across components | `injectX()` function |
| Styles | Shared partials, mixins, and tokens; never copy rule blocks |

Before creating any of these, search the repo's shared components,
directives, pipes, services, and styles (`code-reuse/reuse-map.md`). Two
components that differ only in bindings or labels should be one component.

## Verify

Run the repo's type-check or build, lint, and narrow tests (`reuse-map.md`).
Tests run zoneless: `await fixture.whenStable()` rather than relying on
`detectChanges` timing. Check rendered UI changes in a browser at the widths
and themes the repo's UI skill requires.

## Review focus

- Plain-field view state that will not render under zoneless/OnPush.
- `effect()` copying state.
- Leaked subscriptions.
- Hand-written loading/error flags where a resource fits.
- Decorator APIs or `*ngIf` in new code.
- Logic in templates.
- Near-duplicate components, pipes, or services.
- Copied SCSS.
- Data access in components.

The full checklist is in `reference.md`.
