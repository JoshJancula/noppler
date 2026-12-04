import { Routes } from "@angular/router";
import { ProcessPage } from "./pages/process/process.page";
import { SettingsPage } from "./pages/settings/settings.page";

export const routes: Routes = [
  { path: "", pathMatch: "full", redirectTo: "process" },
  {
    path: "process",
    component: ProcessPage,
    canDeactivate: [(page: ProcessPage) => page.canLeave()],
  },
  { path: "scrub", redirectTo: "process" },
  { path: "settings", component: SettingsPage },
  { path: "**", redirectTo: "process" },
];
