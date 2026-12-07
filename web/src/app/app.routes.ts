import { Routes } from "@angular/router";
import { ProcessPage } from "./pages/process/process.page";
import { SettingsPage } from "./pages/settings/settings.page";

export const routes: Routes = [
  { path: "", pathMatch: "full", redirectTo: "process" },
  // Kept alive across pages (KeepPagesStrategy), so nothing in progress is lost.
  { path: "process", component: ProcessPage, data: { keep: true } },
  { path: "scrub", redirectTo: "process" },
  { path: "settings", component: SettingsPage },
  { path: "**", redirectTo: "process" },
];
