# Third-party material

Every dependency, vendored standard schema and embedded font, with source, version, licence and
digest. Its licence text is kept under `third_party/`, in the module's path, and is copied
unchanged from the module at the version named here. Nothing else from a third party is in this
tree.

| Name | Source | Version | Licence | Digest | Used for |
|---|---|---|---|---|---|
| golang.org/x/text (unicode/norm) | https://golang.org/x/text | v0.43.0 | BSD-3-Clause | h1:1QivrlhwAsnMOcqgOdl9my7s9OyZl8O5/UGUTJVXoWc= | NFKC normalisation in `tools/leakcheck`; the Go standard library has no exported equivalent |
| github.com/santhosh-tekuri/jsonschema/v6 | https://github.com/santhosh-tekuri/jsonschema | v6.0.3 | Apache-2.0 | h1:1EYB5IzjZawrrnELUi78f9fPu57HuXjmddZPjrls/28= | JSON Schema 2020-12 validation of the published schemas in `internal/schema` tests and, from M1, in the product; the module embeds the public JSON Schema metaschemas |
| SARIF 2.1.0 JSON Schema (errata 01) | https://raw.githubusercontent.com/oasis-tcs/sarif-spec/main/sarif-2.1/schema/sarif-schema-2.1.0.json | 2.1.0 | OASIS IPR policy terms, text in `third_party/schemas/LICENSE.md` (not an OSI licence: the licence holder confirms before release) | SHA-256 `c3b4bb2d6093897483348925aaa73af03b3e3f4bd4ca38cef26dcb4212a2682e`, vendored unmodified as `third_party/schemas/sarif-schema-2.1.0.json` | Validating the SARIF output of `internal/sarif` in its tests |
| Lexend Regular | https://github.com/lexend/lexend | 1.007 | SIL Open Font License 1.1, text in `third_party/lexend/LICENSE` | SHA-256 `b7e7538f59bff1812841d7627f8e49e70fe86438f9f7b397a028c0d05301c874` of the woff2 bytes embedded in the banner | Reading text of the dashboard in `internal/render`, embedded as a woff2 data URI in `internal/render/dashboard/app.css`, and of the banner, embedded in `docs/launch/assets/crosslens-banner-b.svg` |
| Literata (variable, latin) | https://github.com/googlefonts/literata | unversioned release, identified by digest | SIL Open Font License 1.1, text in `third_party/literata/LICENSE` | SHA-256 `fde3d14f78c3431ee5e2f676a46dd18a1dd48ee4d0a71cc76c751f9e6f76f58e` of the woff2 bytes | Headlines of the dashboard in `internal/render`, embedded as a woff2 data URI in `internal/render/dashboard/app.css` |

## Attribution locations

Paths where a third party's name, handle or contact address may appear because a dependency's
licence, notice or provenance record requires it (`release/allowlist.txt`, section `attribution`).
Each such path has a row here.

| Path | Holds |
|---|---|
| `THIRD_PARTY.md` | This provenance record |
| `third_party/golang.org/x/text/LICENSE` | BSD-3-Clause text of golang.org/x/text v0.43.0, copied unchanged; SHA-256 `911f8f5782931320f5b8d1160a76365b83aea6447ee6c04fa6d5591467db9dad` |
| `third_party/github.com/santhosh-tekuri/jsonschema/v6/LICENSE` | Apache-2.0 text of github.com/santhosh-tekuri/jsonschema/v6 v6.0.3, copied unchanged; SHA-256 `c8858a5a76440bbca484e134cf7df46385d090dd18b2c58e650f939258802e5b` |
| `third_party/cloudflare/security-audit-skill/LICENSE` | Cloudflare security-audit-skill MIT licence, copied unchanged; SHA-256 `e598e694aa506650c7192d5ea3be0e50aca0d356ea00551c53429f0b01eb6391` |
| `third_party/schemas/LICENSE.md` | OASIS licence terms for the SARIF schema, copied unchanged; SHA-256 `1ee371a08c4bc2a64cf4382990271676835c3d75bc984560a181de54c88471c5` |
| `third_party/lexend/LICENSE` | SIL Open Font License 1.1 text for Lexend, copied unchanged; SHA-256 `4a277ff326ea77c88502b47f7640b4d22003439b0f86caa22ac807e9ec0f0c46` |
| `third_party/literata/LICENSE` | SIL Open Font License 1.1 text for Literata, copied unchanged; SHA-256 `077adc9a90e47a61a50fb785cb65f164667ebd05fdfd476c3dfec5adbb96bda5` |
| `go.mod` | Module paths of declared dependencies |
| `go.sum` | Module paths and digests of declared dependencies |

## Adapted guidance

The static security lens and reviewer rubric adapt concepts from [Cloudflare’s security-audit-skill](https://github.com/cloudflare/security-audit-skill/tree/c1c8a8c1471069fb0e188eeaff69b8e8db6564a8), MIT. The original notice is in `third_party/cloudflare/security-audit-skill/LICENSE`.
