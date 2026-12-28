import { onMount, onCleanup, type ParentProps } from "solid-js";
import { Router, Route } from "@solidjs/router";
import { StoreProvider, createControlStore } from "./store/store";
import { Rail } from "./shell/Rail";
import { TopBar } from "./shell/TopBar";
import { StatusBar } from "./shell/StatusBar";
import { Overview } from "./views/Overview";
import { Config } from "./views/Config";
import { Health } from "./views/Health";
import { Xray } from "./views/Xray";
import { Global } from "./views/Global";
import { Blueprint } from "./views/Blueprint";
import { Incidents } from "./views/Incidents";
import { Schema } from "./views/Schema";
import { BpManage } from "./views/BpManage";
import { NotFound } from "./views/NotFound";
// import the other views as they are ported (Phase 2)

// Use the server-injected base, not Vite's relative build base or the current
// client route (which may be a deep link). No <base> means Vite dev at /.
export function runtimeRouterBase(): string {
  return document.querySelector("base") ? new URL(document.baseURI).pathname.replace(/\/+$/, "") : "";
}

const hasActiveSelection = () => {
  const s = window.getSelection?.();
  return !!(s && !s.isCollapsed && s.toString().trim());
};

export default function App() {
  const store = createControlStore({ shouldPause: hasActiveSelection });
  onMount(() => {
    void store.refresh();
    store.start();
    onCleanup(() => store.stop());
  });
  const base = runtimeRouterBase();
  const Shell = (props: ParentProps) => (
    <div class="app">
      <Rail />
      <TopBar base={base} />
      <main class="pane">{props.children}</main>
      <StatusBar />
    </div>
  );
  return (
    <StoreProvider store={store}>
      <Router root={Shell} base={base}>
        <Route path="/" component={Overview} />
        <Route path="/config" component={Config} />
        <Route path="/health" component={Health} />
        <Route path="/xray" component={Xray} />
        <Route path="/global" component={Global} />
        <Route path="/bp/:name" component={Blueprint} />
        <Route path="/incidents" component={Incidents} />
        <Route path="/schema" component={Schema} />
        <Route path="/blueprints" component={BpManage} />
        {/* Phase 2 routes added here */}
        <Route path="*" component={NotFound} />
      </Router>
    </StoreProvider>
  );
}
