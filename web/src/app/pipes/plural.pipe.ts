import { Pipe, PipeTransform, inject } from "@angular/core";
import { LocaleService } from "../services/locale.service";

/**
 * Translates a plural key by count: `{{ "scrub.selected" | plural: n }}` reads
 * `scrub.selected.one`, `.few`, `.many` or `.other` for the active language.
 * Impure so it follows language changes, like the translate pipe.
 */
@Pipe({ name: "plural", pure: false })
export class PluralPipe implements PipeTransform {
  private readonly locale = inject(LocaleService);

  transform(key: string, count: number, params: Record<string, unknown> = {}): string {
    return this.locale.plural(key, count, params);
  }
}
