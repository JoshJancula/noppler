# Angular standards reference

## Component shape

```ts
@Component({
  selector: 'app-job-card',
  imports: [FileSizePipe],
  templateUrl: './job-card.component.html',
  host: { class: 'job-card', '[class.is-failed]': 'failed()' },
})
export class JobCardComponent {
  private readonly jobs = inject(JobsService);

  readonly job = input.required<Job>();
  readonly retry = output<string>();

  protected readonly failed = computed(() => this.job().state === 'failed');

  protected retryJob(): void { this.retry.emit(this.job().id); }
}
```

There is no `standalone: true` (default), no explicit `OnPush` (default in
v22), no constructor injection, no decorator inputs, and no data access beyond
delegating to a service.

## Reading data: resource instead of hand-written state

```ts
// Before: three signals, a subscription, a race on fast id changes
// After:
protected readonly job = httpResource<Job>(() => `/api/jobs/${this.id()}`);
// template: @if (job.hasValue()) { ... } @else if (job.error()) { ... } @else { loading }
```

- `value()` throws in the error state. Guard with `hasValue()`.
- Status values: `idle`, `loading`, `reloading`, `resolved`, `error`, `local`.
- `params` returning `undefined` leaves the resource idle. Use this to wait for
  required inputs.
- `id` enables SSR transfer caching. Never set it for user-specific data.
- If an app talks to its backend through a bridge (for example desktop
  bindings) rather than HTTP, use `resource({ params, loader })` wrapping the
  existing service method. Do not add a second client.

## Signal Forms: reusable validation

```ts
const addressSchema = schema<Address>((p) => {
  required(p.street);
  pattern(p.zip, /^\d{5}$/);
});

protected readonly model = signal<Order>({ shipping: emptyAddress(), billing: emptyAddress() });
protected readonly orderForm = form(this.model, (p) => {
  apply(p.shipping, addressSchema);
  apply(p.billing, addressSchema);
});
```

```html
<form [formRoot]="orderForm">
  <input [formField]="orderForm.shipping.street" />
  @if (orderForm.shipping.street().touched() && orderForm.shipping.street().invalid()) { ... }
</form>
```

- Field state signals: `value`, `valid`, `invalid`, `errors`, `touched`,
  `dirty`, `pending`, `disabled`.
- `submit(form, action)` returns `Promise<boolean>`.
- `submitting()` is true while the action runs.
- Server errors are returned from the action as `{ kind, message }`.

## Composition with hostDirectives

```ts
@Directive({ selector: '[appPressable]', host: { role: 'button', '[attr.tabindex]': '0', '(keydown.enter)': 'press.emit()' } })
export class PressableDirective { readonly press = output<void>(); }

@Component({ selector: 'app-chip', hostDirectives: [{ directive: PressableDirective, outputs: ['press'] }], ... })
export class ChipComponent {}
```

- Host directive inputs and outputs are hidden until listed. Use
  `'name: alias'` to rename them.
- Host directives are applied statically. They are constructed before the
  host.
- Composition is transitive. Reuse one directive in place of repeated
  `host` metadata across components.

## Effects: allowed vs not

```ts
// Allowed: sync to a non-signal API
effect(() => localStorage.setItem('theme', this.theme()));
// Not allowed: deriving state. Use computed / linkedSignal
effect(() => this.fullName.set(`${this.first()} ${this.last()}`)); // wrong
protected readonly fullName = computed(() => `${this.first()} ${this.last()}`); // right
```

## Migrating legacy code you touch

When a change edits a legacy component, migrate the members it touches:

- `@Input` to `input()`
- `@Output` to `output()`
- `*ngIf` / `*ngFor` to `@if` / `@for`
- Constructor DI to `inject()`
- Manual `subscribe` to `toSignal` / resource

Leave untouched components alone unless the task is a migration. Angular
ships schematics (`ng generate @angular/core:signal-input-migration`,
`:output-migration`, `:control-flow`, `:inject`) for dedicated migration
changes.

## Review checklist

Reactivity and correctness:

- [ ] View state is signals. Nothing relies on zone.js or Eager change detection.
- [ ] `effect()` only writes to non-signal APIs. Derived state uses `computed` / `linkedSignal`.
- [ ] No leaked subscriptions. RxJS is converted at the edges, with `takeUntilDestroyed` for any remaining subscribe.
- [ ] Async reads use `resource` / `httpResource` with loading, error, and empty states rendered. `value()` is guarded by `hasValue()`.
- [ ] Browser-only APIs are guarded for SSR where the app renders on the server (`afterNextRender`, platform checks).

Reuse and minimalism:

- [ ] The repo's shared components, directives, pipes, and services were searched first. No near-duplicate component or service.
- [ ] Template formatting is a pure pipe, not repeated method calls. Labels and colours come from one table.
- [ ] No copied SCSS rule blocks. Tokens and mixins are used.
- [ ] Components contain no data access, mapping, or validation rules.

API and style:

- [ ] `inject()`. `protected` template members. `readonly` inputs, outputs, and queries.
- [ ] Signal inputs, outputs, and queries in new code. Built-in control flow, with a stable `track` key in every `@for`.
- [ ] `host: {}` object instead of `@HostBinding` / `@HostListener`.
- [ ] `[class.x]` instead of `ngClass` for simple toggles. Event handlers are named for the action.
- [ ] Lifecycle hooks implement their interface and delegate to named methods.

Forms:

- [ ] New forms use Signal Forms. Shared validation is a `schema()` applied with `apply` / `applyEach`.
- [ ] Custom controls implement `FormValueControl` / `FormCheckboxControl` and contain no validation logic.

Security and a11y:

- [ ] No `bypassSecurityTrust*` on unchecked values. No direct DOM HTML injection.
- [ ] Interactive elements are native or carry role, tabindex, and key handlers. ARIA is bound with `[attr.aria-*]` or `[aria-*]`.

Tests:

- [ ] Behaviour is tested through rendered DOM and user actions, awaiting `fixture.whenStable()`. Repo testing stubs (translation, router) are reused.
