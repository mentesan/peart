// @ts-check
import * as api from "/js/api.js";

// docs/ux-flows.md section 3: "qualquer rota redireciona para a configuração inicial" while no
// administrator exists yet. This page is "/" itself, so that redirect is just not navigating away
// once bootstrapStatus answers -- render the setup form here instead of whatever this shell would
// otherwise show. A session or login check is task 9.21's job, not this one's: with an administrator
// already present, this script does nothing further, on purpose.
async function boot() {
  let status;
  try {
    status = await api.bootstrapStatus();
  } catch {
    return;
  }
  if (status.admin_exists) return;

  const content = document.querySelector(".app-content");
  if (!content) return;
  await import("/js/components/admin-setup.js");
  content.appendChild(document.createElement("peart-admin-setup"));
}

boot();
