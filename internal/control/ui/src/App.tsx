import { createEffect, on, onMount, onCleanup, type ParentProps } from "solid-js";
import { Router, Route, useLocation } from "@solidjs/router";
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
    store.start();
    onCleanup(() => store.stop());
  });
  const base = runtimeRouterBase();
  const Shell = (props: ParentProps) => {
    const location = useLocation();
    createEffect(on(() => location.pathname, (pathname) => {
      const route = pathname.slice(base.length).replace(/\/+$/, "") || "/";
      void store.enter(route);
    }));
    let main!: HTMLElement;
    return (
      <div class="app">
        <style>{SKIP_LINK_CSS}</style>
        <a
          class="skip-link"
          href={location.pathname + location.search + "#main-content"}
          onClick={(event) => {
            if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
            event.preventDefault();
            main.focus();
          }}
        >
          Skip to main content
        </a>
        <Rail />
        <TopBar base={base} />
        <main ref={main} id="main-content" class="pane" tabIndex={-1}>{props.children}</main>
        <StatusBar />
      </div>
    );
  };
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

const SKIP_LINK_CSS = `
.skip-link {
  position:fixed;
  inset-block-start:8px;
  inset-inline-start:8px;
  z-index:10;
  padding:8px 12px;
  border-radius:var(--r-control);
  background:var(--panel2);
  color:var(--tx);
}
.skip-link:not(:focus) { clip-path:inset(50%); }
`;
