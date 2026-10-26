// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { html } from "lit";
import { BaseElement } from "../base.js";
import * as api from "../api.js";

/**
 * PeartFindingTechniques is "which techniques this finding covers", as one element mounted wherever a
 * finding is being worked on (task EDITOR-REDESIGN).
 *
 * It used to be a private section of finding-editor.js, which meant it existed while editing an
 * existing finding and nowhere else -- in particular not while creating one, including the cockpit's
 * own create-from-technique, where the finding is linked to a technique the moment it exists and the
 * interface said nothing about it. Reported directly: "o multivínculo não é descobrível". Being an
 * element rather than a method is what lets both surfaces show the identical thing, which is the same
 * reason peart-finding-drawer exists.
 *
 * The links themselves are the server's (tasks FINAL-1 and FINAL-2): listed in the finding's own
 * order, where the first is the primary, added and removed one at a time, and never carrying content
 * of their own. Nothing here writes a finding's text.
 *
 * Before the finding exists there is nothing to list and nothing to link -- creation reaches this
 * element with an empty finding-id. It then shows the technique the creation was seeded from, if it
 * was seeded from one, so a pentester creating from the cockpit can see what the finding will answer
 * to; the picker itself appears once the finding does.
 *
 * @element peart-finding-techniques
 * @attr {string} finding-id
 * @attr {string} engagement-id
 * @attr {string} seed-technique-id
 * @attr {string} seed-step-id
 * @fires peart-finding-techniques-changed detail: {links} -- what the finding covers right now, for a
 *   host that composes from the same list (finding-editor.js's own tabs).
 */
export class PeartFindingTechniques extends BaseElement {
  static properties = {
    findingId: { type: String, attribute: "finding-id" },
    engagementId: { type: String, attribute: "engagement-id" },
    seedTechniqueId: { type: String, attribute: "seed-technique-id" },
    seedStepId: { type: String, attribute: "seed-step-id" },
    /** Set by a host whose finding may not exist yet: returns the id of a finding to link to,
     * creating one if it has to, or "" if it could not. See _linkTechnique.
     * @type {(() => Promise<string>) | null} */
    ensureFinding: { attribute: false },
    _links: { state: true },
    _seedLabel: { state: true },
    _seedCode: { state: true },
    _linkPairs: { state: true },
    _selectedPair: { state: true },
    _linkError: { state: true },
    _linkBusy: { state: true },
    _adding: { state: true },
  };

  constructor() {
    super();
    this.findingId = "";
    this.engagementId = "";
    this.seedTechniqueId = "";
    this.seedStepId = "";
    /** @type {(() => Promise<string>) | null} */
    this.ensureFinding = null;
    /** @type {import("../api.js").FindingTechnique[]} */
    this._links = [];
    this._seedLabel = "";
    this._seedCode = "";
    /** @type {{technique_id: string, technique_title: string, methodology_step_id: string,
     *   step_title: string, key: string}[]} */
    this._linkPairs = [];
    this._selectedPair = "";
    this._linkError = "";
    this._linkBusy = false;
    this._adding = false;
    // null for "nothing loaded yet", which here is a matter of reading rather than of correctness,
    // and the difference is worth stating because the sibling case is not the same. The creation form
    // does mount this element with no finding and no seed, so "" is a legitimate value for either
    // property -- but _refresh keys on the pair, and a composite no real pair can spell as the empty
    // string cannot collide with "" the way evidence-annotator.js's own sentinel could, where the key
    // IS the finding id. There the distinction is load-bearing and has a test; here it is not, and
    // saying otherwise would be claiming a guard this code does not need.
    /** @type {string | null} */
    this._loadedKey = null;
    // The same shape, for the pairs: which engagement they were loaded for. Null for "never loaded",
    // so an element mounted with no engagement still loads once it is given one (task
    // STATE-THAT-RENDERS-IS-DECLARED).
    /** @type {string | null} */
    this._loadedPairsKey = null;
  }

  async connectedCallback() {
    await super.connectedCallback();
    this._refresh();
    // The pairs a link may name come from the engagement's own methodology, never from the finding
    // (task MULTILINK-CREATE). They used to be loaded from inside _loadLinks, which meant they only
    // existed once a finding did -- so on the creation screen the picker had nothing to offer and did
    // not render at all, and whether it ever appeared depended on some unrelated gesture having
    // created a draft by accident. Nothing about them needs a finding.
    this._loadLinkPairs();
  }

  /** @param {Map<string, unknown>} changed */
  updated(changed) {
    // The create surface mounts this before the finding exists and hands it the id the moment a draft
    // is produced; that is a property change, not a fresh mount, so the load has to follow the
    // property rather than only connectedCallback.
    if (changed.has("findingId") || changed.has("seedTechniqueId")) this._refresh();
    if (changed.has("engagementId")) this._loadLinkPairs();
  }

  /**
   * Loads what this element announces, once per finding it is actually asked about.
   *
   * Both entrances lead here: connectedCallback owns the first load, and updated() follows a later
   * property change, which the creation form produces when its draft finally exists. On a first
   * render both fire -- the properties have only just been applied from the attributes, so updated()
   * sees them as changed -- and this element announced peart-finding-techniques-changed twice for
   * every mount. Measured: two announces per mount, four per finding opened, since entering edit mode
   * rebuilds this element from a different template. Every listener paid for each one;
   * finding-editor.js's own compliance read is where it showed up as four requests.
   *
   * The key is what the load depends on, so an announce happens when the answer could differ and not
   * when a property was merely reassigned its own value. Not a debounce or a timer: those hide the
   * count behind the clock, and the next person to measure finds a number that depends on machine
   * speed.
   *
   * _loadLinks is still called directly by _linkTechnique and _unlinkTechnique, which is what keeps
   * linking and unlinking announcing immediately -- the key guards the property path, not the writes.
   */
  _refresh() {
    const key = `${this.findingId}|${this.seedTechniqueId}`;
    if (key === this._loadedKey) return;
    this._loadedKey = key;
    if (this.findingId) {
      this._loadLinks();
      return;
    }
    this._links = [];
    this._loadSeedLabel();
  }

  /**
   * The finding's own technique links, in the finding's own order.
   *
   * Failures leave the section empty rather than failing whatever hosts it: the links are an addition
   * to a screen whose job is writing a finding, and a finding must stay writable when they cannot
   * load.
   */
  async _loadLinks() {
    // _loadedKey is what _refresh already writes before calling this, and it is this read's own
    // freshness key: it moves whenever findingId or seedTechniqueId does, which is exactly when an
    // answer in flight stops describing what the element is about.
    //
    // The write and the announce are suppressed together, never one without the other. Announcing
    // without writing would send links this element does not hold; writing without announcing would
    // leave it holding links nobody downstream knows about. And the announce is the half that
    // escapes: finding-create.js and finding-editor.js both listen, and the editor derives its
    // compliance controls from what arrives there, so a late list would not stay inside this
    // component (task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE).
    const key = this._loadedKey;
    let links;
    try {
      links = await api.listFindingTechniques(this.findingId);
    } catch {
      if (key !== this._loadedKey) return;
      this._links = [];
      this._announce();
      return;
    }
    if (key !== this._loadedKey) return;
    this._links = links;
    this._announce();
  }

  _announce() {
    this.dispatchEvent(new CustomEvent("peart-finding-techniques-changed", {
      bubbles: true, composed: true, detail: { links: this._links },
    }));
  }

  /** The seeded technique's own name, for the one case where there is no finding to ask: creation
   * from the cockpit, where what the finding will cover is already decided.
   *
   * The raw id is never shown while this is in flight, and never shown if it fails either: an opaque
   * ULID in a chip tells the pentester nothing, so the row says the technique is loading and then
   * says which one it is. _seedLabel carries the full "code — title" for the chip's own title
   * attribute (task EDITOR-ADJUST-5's compact chip); _seedCode is the code alone, what the chip's
   * body actually shows. */
  async _loadSeedLabel() {
    this._seedLabel = "";
    this._seedCode = "";
    if (!this.seedTechniqueId) return;
    try {
      const technique = await api.getTechnique(this.seedTechniqueId, document.documentElement.lang);
      this._seedLabel = `${technique.external_id} — ${technique.title}`;
      this._seedCode = technique.external_id;
    } catch {
      this._seedLabel = "";
      this._seedCode = "";
    }
  }

  /**
   * Every (step, technique) pair the engagement's adopted methodology has, which is the only thing a
   * link may name -- the server refuses anything else (task FINAL-2), and offering only real pairs is
   * how the picker agrees with that instead of finding out by being refused.
   */
  async _loadLinkPairs() {
    // Keyed like _refresh above, and for the same reason. Both entrances lead here -- connectedCallback
    // owns the first load and updated() follows a later change of engagementId -- and on a first render
    // both fire, because the property has only just been applied from the attribute. That cost two
    // GETs of the engagement's methodology and two of the technique list on every mount, in the editor
    // and in the creation form alike (task STATE-THAT-RENDERS-IS-DECLARED). The key makes the load
    // follow the engagement the pairs depend on, rather than the number of entrances.
    //
    // An empty engagement records no key: there is nothing to have loaded, and the element must still
    // load when a host hands it one later.
    if (!this.engagementId) {
      this._linkPairs = [];
      return;
    }
    if (this.engagementId === this._loadedPairsKey) return;
    this._loadedPairsKey = this.engagementId;
    try {
      const methodology = await api.getEngagementMethodology(this.engagementId);
      // A step names its techniques by id and external id only, so the titles come from the technique
      // list itself -- one call, not one per pair.
      const titles = new Map();
      try {
        for (const technique of await api.listTechniques()) {
          titles.set(technique.id, technique.title);
        }
      } catch {
        // Falls back to the external id below, which still identifies the technique.
      }
      const pairs = [];
      for (const step of methodology.steps) {
        for (const technique of step.techniques) {
          pairs.push({
            technique_id: technique.technique_id,
            technique_title: titles.get(technique.technique_id) ?? technique.external_id,
            methodology_step_id: step.id,
            step_title: step.title,
            key: `${technique.technique_id}:${step.id}`,
          });
        }
      }
      this._linkPairs = pairs;
    } catch {
      // No methodology bound, or it could not be read: the section still lists what is linked and
      // still unlinks; there is simply nothing to offer adding.
      this._linkPairs = [];
    }
  }

  /**
   * Links the technique the picker is showing. Never touches the finding's own content: a link says
   * which technique this finding answers to, and what it says is the pentester's, written once.
   *
   * The two refusals the route can give are both about this request and both said plainly: the
   * finding already links that technique under that step (409), or the step does not run it in this
   * engagement's methodology (422 on technique_id).
   */
  async _linkTechnique() {
    const pair = this._linkPairs.find((p) => p.key === this._selectedPair);
    if (!pair) return;
    this._linkBusy = true;
    this._linkError = "";
    try {
      // On the creation screen the finding does not exist until something real is written, and adding
      // a technique is something real (task MULTILINK-CREATE). The host owns that decision -- it is
      // the one that knows how a draft is made, and for a seeded creation that route links the seeded
      // technique as the primary one -- so this asks rather than creating anything itself. The editor
      // passes no callback: there, the finding is already the thing being edited.
      let findingId = this.findingId;
      if (!findingId && this.ensureFinding) findingId = await this.ensureFinding();
      if (!findingId) return;
      await api.linkFindingTechnique(findingId, {
        technique_id: pair.technique_id,
        methodology_step_id: pair.methodology_step_id,
      });
      this._selectedPair = "";
      this._adding = false;
      // The host reflects the new id back through the attribute, but this element is the one that
      // just created the link and should not wait a render to show it.
      this.findingId = findingId;
      await this._loadLinks();
    } catch (err) {
      const status = /** @type {{status?: number}} */ (err)?.status;
      this._linkError = status === 409
        ? this.t("findingEditor.techniqueAlreadyLinked")
        : api.apiErrorMessage(err, this.t("findingEditor.techniqueLinkError"));
    } finally {
      this._linkBusy = false;
    }
  }

  /**
   * Unlinks one technique. Removing the primary one promotes the next -- the store renumbers, and the
   * finding's content stays exactly as it was, because there was never any content per technique to
   * carry over.
   * @param {import("../api.js").FindingTechnique} link
   */
  async _unlinkTechnique(link) {
    this._linkBusy = true;
    this._linkError = "";
    try {
      await api.unlinkFindingTechnique(this.findingId, link.technique_id, link.methodology_step_id);
      await this._loadLinks();
    } catch (err) {
      this._linkError = api.apiErrorMessage(err, this.t("findingEditor.techniqueUnlinkError"));
    } finally {
      this._linkBusy = false;
    }
  }

  render() {
    const linked = new Set(this._links.map((l) => `${l.technique_id}:${l.methodology_step_id}`));
    // Not gated on findingId any more: on the creation screen there is no finding yet and linking is
    // exactly the gesture that should be able to bring one into being.
    //
    // The seeded pair is filtered out along with the real links while there is no finding: creating
    // from a technique links that technique first, so offering it here would be offering the one
    // choice guaranteed to come back 409 -- a refusal the pentester did nothing to earn.
    const seedKey = `${this.seedTechniqueId}:${this.seedStepId}`;
    const available = this._linkPairs.filter(
      (p) => !linked.has(p.key) && !(!this.findingId && this.seedTechniqueId && p.key === seedKey),
    );
    return html`
      <section class="peart-card peart-finding-techniques">
        <div class="peart-card-head peart-finding-techniques-head">
          <h3>${this.t("findingEditor.techniquesHeading")}</h3>
          <span class="peart-finding-techniques-hint">${this.t("findingTechniques.primaryHint")}</span>
        </div>
        <div class="peart-card-body">
          ${this._linkError ? html`<p class="peart-finding-lock-conflict">${this._linkError}</p>` : ""}
          ${this._links.length > 0 ? this._renderLinks() : this._renderNothingLinked()}
          ${available.length === 0 ? "" : this._renderAdd(available)}
        </div>
      </section>
    `;
  }

  /** Task EDITOR-ADJUST-5's compact chip, matching the mockup: the code and the step, not the full
   * name -- a title with room for one carries the same information as ten, and the mockup's own
   * chips read as a compact row precisely because they never spend width on it. The full name is
   * still one hover away, in the chip's own title attribute. */
  _renderLinks() {
    return html`
      <ul class="peart-finding-technique-list">
        ${this._links.map(
          (link, i) => html`
            <li
              class="peart-finding-tchip ${i === 0 ? "peart-finding-tchip--primary" : ""}"
              title=${link.technique_title}
            >
              ${i === 0
                ? html`<span class="peart-finding-tchip-star">★ ${this.t("findingEditor.primaryTechnique")}</span>`
                : ""}
              <span class="peart-finding-tchip-code">${link.technique_external_id}</span>
              <span class="peart-finding-tchip-step">· ${link.step_title}</span>
              <button
                type="button" class="peart-finding-tchip-remove" ?disabled=${this._linkBusy}
                aria-label="${this.t("findingEditor.unlinkTechnique")}: ${link.technique_title}"
                @click=${() => this._unlinkTechnique(link)}
              >&times;</button>
            </li>
          `,
        )}
      </ul>
    `;
  }

  /** Nothing linked yet, which before the finding exists is not the same sentence: a creation seeded
   * from a technique already knows what it will cover, and saying "none" there would be wrong by the
   * time anyone finished reading it. */
  _renderNothingLinked() {
    if (!this.findingId && this.seedTechniqueId) {
      return html`
        <ul class="peart-finding-technique-list">
          <li class="peart-finding-tchip peart-finding-tchip--primary" title=${this._seedLabel}>
            <span class="peart-finding-tchip-star">★ ${this.t("findingEditor.primaryTechnique")}</span>
            <span class="peart-finding-tchip-code">${this._seedCode || this.t("cockpit.detailLoading")}</span>
            <span class="peart-finding-tchip-step">· ${this.t("findingTechniques.linkedOnCreate")}</span>
          </li>
        </ul>
      `;
    }
    return html`<p class="peart-card-empty">${this.t("findingEditor.noTechniques")}</p>`;
  }

  /** @param {{technique_title: string, step_title: string, key: string}[]} available */
  _renderAdd(available) {
    if (!this._adding) {
      return html`
        <button
          type="button" class="peart-finding-technique-add-toggle"
          @click=${() => { this._adding = true; }}
        >
          ${this.t("findingEditor.linkTechniqueAction")}
        </button>
      `;
    }
    return html`
      <div class="peart-finding-technique-add">
        <label class="peart-field">
          <span>${this.t("findingEditor.addTechnique")}</span>
          <select
            name="link_technique" .value=${this._selectedPair}
            @change=${(/** @type {Event} */ e) => {
              this._selectedPair = /** @type {HTMLSelectElement} */ (e.target).value;
            }}
          >
            <option value=""></option>
            ${available.map(
              (pair) => html`<option value=${pair.key}>
                ${pair.technique_title} — ${pair.step_title}
              </option>`,
            )}
          </select>
        </label>
        <button
          type="button" class="peart-button peart-button--secondary"
          ?disabled=${this._linkBusy || this._selectedPair === ""}
          @click=${this._linkTechnique}
        >
          ${this.t("findingEditor.linkTechnique")}
        </button>
      </div>
    `;
  }
}
customElements.define("peart-finding-techniques", PeartFindingTechniques);
