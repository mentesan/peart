// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import * as api from "/js/api.js";

// docs/ux-flows.md section 3: "qualquer rota redireciona para a configuração inicial" while no
// administrator exists yet. This page is "/" itself, so that redirect is just not navigating away
// once bootstrapStatus answers -- render the setup form here instead of whatever this shell would
// otherwise show.
//
// Once an administrator exists, task 9.21 takes over: <peart-header-identity> (and, since task
// 10.1, <peart-nav> alongside it, in the sidebar since task REDESIGN-NAV) is mounted only now, never
// unconditionally in index.html's own markup, because its own redirect-to-/login.html on no session
// would otherwise fire during the first-boot flow above, which has no session to check yet by
// design. The sidebar element itself is created here for the same reason: an empty charcoal column
// beside the first-boot form would be a navigation bar for an installation that has no accounts.
//
// Task PAINEL replaces <peart-engagement-panel> with <peart-portfolio-dashboard> here: "/" is the
// nav's own "Painel" link (nav-menu.js), and the portfolio home aggregate is what that link is
// named for -- <peart-engagement-panel> is retired (still in the tree, no longer mounted anywhere;
// its own former lead-assignment and framework-adoption UI moved to engagement.html, the only
// capability it had that the new dashboard does not also cover). <peart-portfolio-dashboard> is
// what now actually proves a session is valid -- its own GET /portfolio/dashboard call 401s
// exactly when header-identity's GET /auth/session already would have, so the dashboard's real
// content only ever appears once both agree the caller is signed in.
async function boot() {
  let status;
  try {
    status = await api.bootstrapStatus();
  } catch {
    return;
  }

  const content = document.querySelector(".app-content");
  const topbar = document.querySelector(".app-topbar");
  if (!content || !topbar) return;

  if (!status.admin_exists) {
    await import("/js/components/admin-setup.js");
    content.appendChild(document.createElement("peart-admin-setup"));
    return;
  }

  // The sidebar is built here rather than written into the page (task REDESIGN-NAV) for the same
  // reason the two elements inside it always were: this page has no session during first boot, and
  // both of them assume one. Every other page carries the aside in its own markup, because every
  // other page is only ever reached with a session already established.
  const sidebar = document.createElement("aside");
  sidebar.className = "app-sidebar";
  sidebar.setAttribute("aria-label", "PEART");
  document.body.insertBefore(sidebar, document.body.firstChild);

  await import("/js/components/nav-menu.js");
  sidebar.appendChild(document.createElement("peart-nav"));

  await import("/js/components/header-identity.js");
  sidebar.appendChild(document.createElement("peart-header-identity"));

  await import("/js/components/nav-burger.js");
  topbar.appendChild(document.createElement("peart-nav-burger"));

  await import("/js/components/header-title.js");
  const title = document.createElement("peart-header-title");
  title.setAttribute("key", "pageTitle.panel");
  topbar.appendChild(title);

  await import("/js/components/portfolio-dashboard.js");
  content.appendChild(document.createElement("peart-portfolio-dashboard"));
}

boot();
