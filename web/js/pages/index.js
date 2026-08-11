// @ts-check
import * as api from "/js/api.js";

// docs/ux-flows.md section 3: "qualquer rota redireciona para a configuração inicial" while no
// administrator exists yet. This page is "/" itself, so that redirect is just not navigating away
// once bootstrapStatus answers -- render the setup form here instead of whatever this shell would
// otherwise show.
//
// Once an administrator exists, task 9.21 takes over: <peart-header-identity> (and, since task
// 10.1, <peart-nav> alongside it) is mounted only now, never unconditionally in index.html's own
// markup, because its own redirect-to-/login.html on no session would otherwise fire during the
// first-boot flow above, which has no session to check yet by design. <peart-engagement-panel> is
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
  const headerRight = document.querySelector(".app-header-right");
  if (!content || !headerRight) return;

  if (!status.admin_exists) {
    await import("/js/components/admin-setup.js");
    content.appendChild(document.createElement("peart-admin-setup"));
    return;
  }

  await import("/js/components/nav-menu.js");
  headerRight.appendChild(document.createElement("peart-nav"));

  await import("/js/components/header-identity.js");
  headerRight.appendChild(document.createElement("peart-header-identity"));

  await import("/js/components/engagement-panel.js");
  content.appendChild(document.createElement("peart-engagement-panel"));
}

boot();
