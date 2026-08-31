// @ts-check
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
// beside the first-boot form would be a navigation bar for an installation that has no accounts. <peart-engagement-panel> is
// what actually proves a session is valid -- its own GET /engagements call 401s exactly when
// header-identity's GET /auth/session already would have, so the panel's real content only ever
// appears once both agree the caller is signed in.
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

  await import("/js/components/engagement-panel.js");
  content.appendChild(document.createElement("peart-engagement-panel"));
}

boot();
