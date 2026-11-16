import { Injectable, inject } from "@angular/core";
import { TranslateService } from "@ngx-translate/core";
import { Bridge } from "../models/bridge";

@Injectable({ providedIn: "root" })
export class ApiService {
  private readonly translate = inject(TranslateService);

  get backend(): Bridge {
    const bridge = window.go?.desktop?.Service;
    if (!bridge) {
      throw new Error(this.translate.instant("error.bridge_missing"));
    }
    return bridge;
  }
}
