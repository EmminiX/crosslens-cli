'use strict';
// Behaviour tests for the dashboard script, run by internal/render's Go tests when node is
// installed: node app_driver.js <plain-page.html> <compare-page.html>
//
// The filter, the copy control and the compare marks are script behaviour, so this driver loads
// the real app.js into a hand-rolled DOM stand-in, clicks the real buttons and reads what the
// script drew. No dependency and no network: the pages are the fixture report the Go tests render.
// It prints one line per check and exits non-zero when any check fails.

const fs = require('node:fs');
const vm = require('node:vm');

const appJS = fs.readFileSync(require('node:path').join(__dirname, 'app.js'), 'utf8');
const failures = [];

function check(name, ok, detail) {
  console.log(`${ok ? 'PASS' : 'FAIL'} ${name}${ok || !detail ? '' : ' :: ' + detail}`);
  if (!ok) failures.push(name);
}

// A DOM element stand-in: enough surface for app.js to boot, draw and be read back.
function element() {
  return {
    textContent: '', innerHTML: '', value: '', disabled: false, style: {}, dataset: {},
    attrs: {},
    setAttribute(k, v) { this.attrs[k] = v; },
    classList: { toggle() {} },
    append() {}, remove() {}, focus() {}, select() {}, click() {},
    addEventListener() {},
  };
}

// Loads a rendered page into a fresh environment and runs app.js in it.
// Returns the click simulator, the #content element and the clipboard capture.
function boot(pageHtml) {
  const grab = id => {
    const open = pageHtml.indexOf(`<script id="${id}" type="application/json">`);
    if (open < 0) return null;
    const body = pageHtml.slice(open + `<script id="${id}" type="application/json">`.length);
    return body.slice(0, body.indexOf('</script>'));
  };
  const report = grab('report-data'), compare = grab('compare-data');
  if (report === null) throw new Error('the page has no report data');

  const els = new Map();
  const el = sel => { if (!els.has(sel)) els.set(sel, element()); return els.get(sel); };
  const data = element(); data.textContent = report;
  const cmp = compare === null ? null : Object.assign(element(), { textContent: compare });
  const handlers = {}, clipboard = [];
  const document = {
    querySelector: sel => (sel === '#report-data' ? data : sel === '#compare-data' ? cmp : el(sel)),
    querySelectorAll: () => [],
    documentElement: element(), body: element(), createElement: element,
    addEventListener: (type, fn) => { handlers[type] = fn; },
  };
  const window = { scrollTo() {} };
  const context = vm.createContext({
    document, window, console, structuredClone,
    navigator: { clipboard: { writeText: t => { clipboard.push(t); return Promise.resolve(); } } },
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    setTimeout, clearTimeout,
  });
  vm.runInContext(appJS, context, { filename: 'app.js' });
  // A click on a button with these dataset entries, the way the page's own listener sees one.
  // A ready button can be given, so the copy control's own text can be read after the click.
  const click = (ds, btn) => {
    const b = btn || element();
    b.dataset = ds;
    handlers.click({ target: { closest: s => (s === 'button' ? b : null) } });
  };
  return { click, validate: value => vm.runInContext('validate', context)(value), content: el('#content'), clipboard };
}

const count = (hay, needle) => hay.split(needle).length - 1;
const plain = boot(fs.readFileSync(process.argv[2], 'utf8'));
const page = () => plain.content.innerHTML;
const rendered = fs.readFileSync(process.argv[2], 'utf8');
const payload = rendered.match(/<script id="report-data" type="application\/json">(.*?)<\/script>/s)[1];
for (const [label, mutate] of [
  ['scope count', d => { d.scope.selected.files = 'not a number'; }],
  ['exclusion bytes', d => { d.manifest.exclusions = [{ size: 'not a number' }]; }],
  ['finding line', d => { d.findings[0].source_spans[0].start_line = 'not a number'; }],
  ['receipt redactions', d => { d.receipts.find(r => r.served_spans.length).served_spans[0].redactions = 'not a number'; }],
]) {
  const wrong = JSON.parse(payload);
  mutate(wrong);
  let rejected = false;
  try { plain.validate(wrong); } catch { rejected = true; }
  check(`validation: refuses a wrong ${label}`, rejected);
}
check('report CSP: permits only the hashed dashboard script', /script-src 'sha256-[A-Za-z0-9+/=]+'/.test(rendered));

// --- The summary, drawn by the script ---
check('summary: the overview headline leads with the urgent count',
  page().includes('3 urgent fixes.<br>Start here.'));
check('summary: the metrics count by status',
  page().includes('data-filter="kept"><strong>7</strong>') && page().includes('data-filter="dropped"><strong>6</strong>'));
check('summary: the flow counts every claim once',
  page().includes('<strong>15</strong><span>claims found') && page().includes('<strong>2</strong><span>claims merged') &&
  page().includes('<strong>6</strong><span>set aside') && page().includes('<strong>7</strong><span>to act on'));

// --- The filter: severity and status narrow the Fix first list ---
plain.click({ view: 'fix', filter: 'kept' });
check('filter: every kept finding is listed before filtering', count(page(), 'class="find-row') === 7);
plain.click({ sev: 'P1' });
check('filter: the P1 level shows only the three P1 findings',
  count(page(), 'class="find-row') === 3 && page().includes('Export route returns any record by id') &&
  !page().includes('P3 · '));
plain.click({ sev: 'P0' });
check('filter: a level with no findings says so', page().includes('No findings in this view.'));
plain.click({ sev: 'all' });
plain.click({ filter: 'dropped' });
check('filter: the set-aside group shows the six dropped findings with their state',
  count(page(), 'class="find-row') === 6 && count(page(), 'Set aside by re-read') === 6);
plain.click({ filter: 'unresolved' });
check('filter: the to-settle group is empty on this fixture', page().includes('No findings in this view.'));
plain.click({ filter: 'kept' });

// --- Security verdicts that have no severity still have a row and a decision view ---
const finding = (id, status, policy_severity, security_evidence) => ({
  id, status, title: id, claim: 'Fixture claim', policy_severity, security_evidence, preconditions: [],
});
const pending = finding('S-0001', 'unresolved', '', {
  verdict: 'needs_validation', unseen_fact: 'Scope is unknown', owner_check: 'Ask the owner to verify scope',
});
const rejected = finding('S-0002', 'dropped', '', { verdict: 'rejected', reason: 'The evidence did not support the claim' });
function securityFixture(findings) {
  const data = { ...JSON.parse(payload), findings };
  return boot(rendered.replace(payload, () => JSON.stringify(data)));
}
function hasRow(dashboard, id) {
  return count(dashboard.content.innerHTML, `data-finding="${id}"`) === 1;
}
function showDecision(dashboard, id, decision) {
  dashboard.click({ finding: id });
  dashboard.click({ detail: 'decision' });
  return dashboard.content.innerHTML.includes(decision);
}

const withoutSeverity = securityFixture([pending, rejected]);
withoutSeverity.click({ view: 'fix', filter: 'unresolved' });
check('verdicts: an unscored-only report shows the owner check row once',
  hasRow(withoutSeverity, pending.id) && withoutSeverity.content.innerHTML.includes('<h2>No severity</h2>') &&
  showDecision(withoutSeverity, pending.id, pending.security_evidence.owner_check));
withoutSeverity.click({ view: 'fix', filter: 'dropped' });
check('verdicts: an unscored-only report shows the rejected reason row once',
  hasRow(withoutSeverity, rejected.id) && showDecision(withoutSeverity, rejected.id, rejected.security_evidence.reason));

const mixed = securityFixture([finding('S-0003', 'confirmed', 'P1'), pending, rejected]);
mixed.click({ view: 'fix', filter: 'dropped' });
check('verdicts: a mixed report still shows and opens the set-aside finding',
  hasRow(mixed, rejected.id) && showDecision(mixed, rejected.id, rejected.security_evidence.reason));

const multipleLevels = securityFixture([finding('S-0004', 'unresolved', 'P1'), finding('S-0005', 'unresolved', 'P2'), pending]);
multipleLevels.click({ view: 'fix', filter: 'unresolved' });
check('verdicts: different severity sections do not duplicate the unscored finding',
  ['S-0004', 'S-0005', pending.id].every(id => hasRow(multipleLevels, id)) &&
  count(multipleLevels.content.innerHTML, 'class="find-row') === 3);

// --- The copy control: one finding's fix brief reaches the clipboard ---
plain.click({ finding: 'A-0001' });
check('copy: the detail view draws the copy control for the finding', page().includes('data-copy="A-0001"'));
const btn = element();
plain.click({ copy: 'A-0001' }, btn);
setImmediate(() => {
  const brief = (plain.clipboard[0] || '').split('\n');
  check('copy: the brief is four lines', brief.length === 4, JSON.stringify(brief));
  check('copy: the header names the finding, its severity and its title',
    /^crosslens A-0001 · P1 · Export route returns any record by id$/.test(brief[0] || ''), brief[0]);
  check('copy: the file line gives path and line range for pasting into an agent',
    /^File: service\/objects\.py:17-22$/.test(brief[1] || ''), brief[1]);
  check('copy: the claim and the evidence travel with it',
    (brief[2] || '').startsWith('Claim: ') && (brief[3] || '').startsWith('Evidence: ') &&
    brief[3].includes('record = models.get(object_id)'), brief[3]);
  check('copy: the button confirms the copy', btn.textContent === 'Copied', btn.textContent);

  // --- The compare page: new, fixed and still-open marks on the fixture ---
  const compared = boot(fs.readFileSync(process.argv[3], 'utf8'));
  const cpage = () => compared.content.innerHTML;
  check('compare: the overview states the marks against the older report',
    cpage().includes('Since report run-older: 1 new, 1 fixed, 6 still open.'));
  compared.click({ view: 'fix', filter: 'kept' });
  check('compare: the new finding is marked New',
    cpage().includes('class="tag cmp new">New</span>') && cpage().includes('A-0007'));
  check('compare: the other kept findings are marked Still open',
    count(cpage(), 'class="tag cmp">Still open</span>') === 6);

  console.log(failures.length === 0 ? 'DASHBOARD DRIVER PASS' : `DASHBOARD DRIVER FAIL (${failures.length})`);
  process.exit(failures.length === 0 ? 0 : 1);
});
