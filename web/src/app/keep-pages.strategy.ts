import { Injectable } from "@angular/core";
import { ActivatedRouteSnapshot, BaseRouteReuseStrategy, DetachedRouteHandle } from "@angular/router";

/**
 * Keeps pages whose route has `data: { keep: true }` alive while another
 * page is shown, so leaving Process for Settings and coming back returns to
 * the same files, scan, review and results.
 */
@Injectable()
export class KeepPagesStrategy extends BaseRouteReuseStrategy {
  private readonly kept = new Map<string, DetachedRouteHandle>();

  override shouldDetach(route: ActivatedRouteSnapshot): boolean {
    return route.routeConfig?.data?.["keep"] === true;
  }

  override store(route: ActivatedRouteSnapshot, handle: DetachedRouteHandle | null): void {
    const key = route.routeConfig?.path;
    if (key === undefined) {
      return;
    }
    if (handle) {
      this.kept.set(key, handle);
    } else {
      this.kept.delete(key);
    }
  }

  override shouldAttach(route: ActivatedRouteSnapshot): boolean {
    return this.kept.has(route.routeConfig?.path ?? "");
  }

  override retrieve(route: ActivatedRouteSnapshot): DetachedRouteHandle | null {
    return this.kept.get(route.routeConfig?.path ?? "") ?? null;
  }
}
