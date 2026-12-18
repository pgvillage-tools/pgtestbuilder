# Masking design

Status: stages M1 (policy, detection, Masking tab), M2 (masking engine, NL methods, audit report), M3 (key columns), M4 (free text, JSON, arrays, shuffle) and M5 (preview, tests) built. Complements the [design](overview.md) (section 7: data flow and transformations).

Version 1.1.0 (2026-11-18) added: Type4Type (§4) and the fallback method (§2), updating rules
after Detect (§2), locale files and *New locale...* (§5), BE removed as a locale (§5), scrub fixes
(§5, §10) and faster JSON masking (§9).

Version 1.2.0 (2026-11-19) added: *Detect* skips ignored tables and tables with 0 rows, reads text
values up to 4,000 characters and skips a table that fails or times out instead of stopping (§3).

---

## 1. Goals and agreed decisions

pgTestBuilder is used in a large environment, on many databases, with every kind of data.
Masking must therefore be a general, extensible system.

| Decision | Choice |
|---|---|
| Column looks sensitive but has no rule | **Warning only** – the Build continues; the DBA is the boss. Shown in the Masking tab, the Log and the audit report. |
| Masking key | **Random key per Build**, never stored or shown. Consistent within one Build, different every Build, not traceable afterwards. |
| Fake data locale | **Mixable in layers** (policy → database → column → per row). **NL, DE, UK** + neutral built in; more via locale files (§5). |
| Key columns | **Only key-safe methods** (one-to-one mapping, long keyed hash). All other methods are blocked on keys. |
| Where masking runs | **On the server**, as SQL in the COPY from the source: unmasked data never leaves the server during a Build. |

---

## 2. Policy and profile

### Masking policy (central, shared across databases)

A JSON file in the policy folder (default `policies/`, next to `profiles/`), e.g.
`policies/default.json`. A database profile refers to a policy by name and may override any
column. A policy contains:

- **detectors** – name patterns and content patterns, each with a *category*;
- **category → method** – the default method per category;
- **locale** – the default locale for fake values;
- **dictionaries** – which dictionary files to use (built-in or own, see section 5).

```json
{
  "version": 1,
  "name": "default",
  "locale": "NL",
  "categories": {
    "email":       { "method": "fake_email" },
    "first_name":  { "method": "fake_first_name" },
    "last_name":   { "method": "fake_last_name" },
    "full_name":   { "method": "fake_full_name" },
    "phone":       { "method": "fake_phone" },
    "street":      { "method": "fake_street" },
    "postcode":    { "method": "fake_postcode" },
    "city":        { "method": "fake_city" },
    "birth_date":  { "method": "date_shift", "days": 30 },
    "bsn":         { "method": "fake_bsn" },
    "iban":        { "method": "fake_iban" },
    "credit_card": { "method": "partial", "keep_last": 4 },
    "ip_address":  { "method": "fake_ip" },
    "salary":      { "method": "noise", "percent": 10 },
    "free_text":   { "method": "lorem" },
    "json_pii":    { "method": "json", "options": { "allow": [] } }
  },
  "strict_privacy": false,
  "possibly_sensitive_floor": { "min_values": 3, "min_share": 0.01 },
  "sample_text_chars": 4000,
  "name_detectors": [
    { "pattern": "(^|_)(e_?mail|mail_?address|emailadres)($|_)", "category": "email" },
    { "pattern": "(^|_)(first_?name|voornaam|roepnaam)($|_)",   "category": "first_name" },
    { "pattern": "(^|_)(bsn|burgerservicenummer|sofi_?nr)($|_)", "category": "bsn" }
  ],
  "content_detectors": [
    { "detector": "email", "category": "email", "min_share": 0.3 },
    { "detector": "iban",  "category": "iban",  "min_share": 0.3 },
    { "detector": "bsn",   "category": "bsn",   "min_share": 0.5 }
  ],
  "dictionaries": { "NL": ["builtin:nl"], "neutral": ["builtin:neutral"] }
}
```

### Profile (per database)

The existing `column_rules` in the profile hold the DBA's decisions per column:

```json
"policy": "default",
"locale": "NL",
"column_rules": {
  "customers.email":         { "method": "fake_email" },
  "customers.name":          { "method": "fake_full_name" },
  "addresses.street":        { "method": "fake_street", "locale_from": "country_code" },
  "employees.salary":        { "method": "noise", "percent": 15 },
  "customer_contacts.phone": { "method": "keep", "reason": "already synthetic" },
  "app_settings.value":      { "method": "not_sensitive" }
}
```

`keep` = deliberately not masked (with a reason, shown in the audit report);
`not_sensitive` = the detector was wrong (no warning anymore).

**Fallback method** (1.1.0). A sensitive-looking column whose category method does not fit it
(e.g. a phone number in a `bigint` column: `fake_phone` only works on text) gets no rule from
*Apply suggestions*, so it stays "sensitive-looking, no rule" and the command line stops on it.
With a fallback in the policy:

```json
"fallback_method": "type4type",
```

such columns get that method instead (also with "Update N rules" after Detect or a policy
change). Never in place of a fitting method, never on key columns (those keep `key_map` /
`key_hash`), and on a UNIQUE column Type4Type uses its one-to-one form (1.4.3; before: `key_map`). The
rule records why, e.g. `"reason": "fallback (phone: fake_phone does not fit bigint)"`; the Masking
tab, the Log and the audit report show it, so you can choose a better method. Without the line
(the default) nothing changes. Keys, `keep` and `not_sensitive` cannot be the fallback.

**Policy changes.** On Save the profile also records which policy its rules were reviewed with
(`policy_fingerprint`) and what that policy suggested per sensitive-looking column
(`policy_suggestions`, "category:method"). When the policy is different on the next load (an
extended `default.json`, a new pgTestBuilder version), the tool lists what changed for this
schema: newly sensitive-looking columns, columns with another suggestion and columns no longer
detected. It offers to update the rules that still follow the old suggestion; rules the DBA
chose differently (e.g. `date_truncate` instead of `date_shift`) are listed but left alone.
Saving the profile records the new policy. Until then the Masking tab shows "the policy changed
since the rules were saved", the Build log warns, and the audit report says so in the Policy
row (`{{policy_status}}` in a template). A profile saved before this existed gets a list of the
rules that differ from the current suggestion (some may be deliberate) instead.

**Changes after Detect** (1.1.0). Detect works the same way: after a run the tool compares what
the policy suggests per column before and after the new results. If something changed (e.g.
`customers.name` turns out to hold company names: `fake_full_name` → `fake_company`, or a column
is newly sensitive-looking) it shows the list and offers "Update N rules" for the rules that
still follow the old suggestion or have no rule yet. Rules the DBA chose differently are listed
but left alone; a rule that already is the new suggestion is not listed. Save the profile to
keep the updated rules.

---

## 3. Detection (the tool suggests, the DBA decides)

1. **By column name** – regular expressions from the policy, Dutch and English
   (`email`, `e_mail`, `emailadres`, `voornaam`, `achternaam`, `geboortedatum`, `bsn`, `iban`,
   `telefoon`, `postcode`, `straat`, `huisnummer`, `woonplaats`, `salaris`, …).
2. **By content** – a small sample per text column on the source (e.g. 1,000 rows, read-only),
   checked with detectors: email, IBAN (mod-97 check), BSN (11-check), phone (NL formats),
   postcode (1234 AB), IP address, credit card (Luhn), NL license plate, date of birth in text.
   A column is suggested when at least `min_share` of the non-empty sample values match.
   Not sampled (1.2.0): ignored tables and tables with 0 rows according to the statistics
   (their earlier results are kept). Text values are read up to 4,000 characters. Every table is
   sampled in a savepoint with a 60-second limit: a table that fails is skipped with a warning
   (Log and a message) and the others are still sampled.
3. **By type and context** – `date` columns named like birth/geboorte, `numeric` columns named
   like salary/salaris/inkomen, large `text` columns as free text candidates.

Added in November 2026 (also merged into an existing `policies/default.json`):

| Category | Recognises (examples) | Default method |
|---|---|---|
| `id_document` | `document_number`, `passport_number`, `paspoortnummer`, `id_card_nr`, `rijbewijsnummer` (exact names, so `document_type` stays readable) | `key_map` |
| `username` | `username`, `user_name`, `login`, `login_name`, `loginnaam`, `gebruikersnaam`, `account_name`, `benutzername`, `nom_d_utilisateur` (exact names, so `login_ip` or `last_login` stay readable; 1.4.3, added in memory to a policy file without it) | `fake_username` |
| `full_name` | also `third_party_name`, `driver_name`, `contact_person`, `partner_name`, `employee_name`, `customer_name`, `beneficiary` / `begunstigde` (exact names, not every `…_name`) | `fake_full_name` |
| `address` | a whole address in one text column: `from_address`, `to_address`, `home_address`, `delivery_address`, `bezoekadres`, … | `fake_address` |
| `salary` | also `gross`, `net`, `bruto`, `netto`, `pension`, `bonus`, `loonheffing` – numeric columns in pay tables only (`payslip`, `payroll`, `salar…`, `loon`, `contract`) | `noise` |
| `free_text` | also `reason` / `reden`, `summary` / `samenvatting`, `feedback`, `explanation`, `motivation`, `evaluation` / `beoordeling` | `lorem` (1.5.0; was `scrub`) |
| `free_text` | health, personnel and money (1.5.0, added in memory to a policy file without it): `diagnose`, `behandeling`, `medisch`, `verzuim`, `ziekte`, `ziekmelding`, `beoordeling`, `functioneringsgesprek`, `schuld`, `beslag`, `loonbeslag`, `diagnosis`, `treatment`, `medical`, `sick_leave`, `sickness`, `illness`, `appraisal`, `performance_review`, `debt`, `garnishment`, `befund`, `behandlung`, `krankheit`, `krankmeldung`, `beurteilung`, `pfändung` | `lorem` |

Added later in November 2026 for the local column names of the pgdemo country templates
(BE, DE, UK; also merged into an existing `policies/default.json`):

| Category | Recognises (examples) |
|---|---|
| `full_name` | card / account holders `titulaire`, `karteninhaber`, `kontoinhaber`, `kaarthouder`; the other party `nom_tiers`, `gegner_name`, `unfallgegner` |
| `credit_card` | `numero_de_carte`, `kartennummer` |
| `address` | `adresse_depart`, `adresse_arrivee`, `adresse_domicile`, `start_adresse`, `ziel_adresse`, `wohnadresse`, `start_address`, `home_address` |
| `free_text` | German compound words ending in `beschreibung`, `begruendung`, `zusammenfassung`, `bemerkung`, `anmerkung` (`schadensbeschreibung`) |
| `first_name` | `forename`, `forenames` |
| `salary` | `monatsgehalt`, `jahresgehalt`, `maandloon`; in pay tables also `brutto`, `netto`, `lohnsteuer`, `rentenbeitrag`, `bedrijfsvoorheffing`, `paye`, `income_tax` |

**Company names** (`company_name`, method `fake_company`): columns named like a company name
(`company_name`, `bedrijfsnaam`, `firmenname`, `raison_sociale`, `employer`, ...), the `name` of a
table of companies (suppliers, leveranciers, lieferanten, fournisseurs, lease_companies, ...),
and by content: a text column where at least 40 % of the sampled values end in a legal form or a
company word (B.V., NV, BV, SRL, SA, GmbH, AG, KG, Ltd, plc, LLP, Holding, Groep, & Zonen, ...).
So `customers.name` with mostly companies becomes `company_name` after Detect, and with mostly
persons stays `full_name`. `fake_company` makes a surname, a trade word and a legal form in the
locale ("Verbeek ICT B.V.", "Hahn Logistik GmbH", "Wilson Media Ltd"); the legal form of the
original is kept when it has one. Also new: the contact person of a company (`contact_name`,
`contactpersoon`, `ansprechpartner`, `personne_de_contact`) → `full_name`.

`scrub` replaces what it can recognise by pattern (emails, phone numbers, IBANs, card numbers,
IP addresses, BSNs, street + number, postcode + town). Names without such a pattern ("Klaas de
Boer") are not found in free text. That is why, since 1.5.0, the default for free text is
`lorem` (the whole text replaced) and `scrub` is a deliberate choice; a column masked with
`scrub` is reported as **partially masked** (see section 11).

**The sample** (1.5.0): Detect reads about 1,000 rows spread over the whole table
(`TABLESAMPLE BERNOULLI` up to a million rows, `TABLESAMPLE SYSTEM` above; small tables and
tables without statistics completely, up to the limit); before 1.5.0 it read the first rows as
stored. Text values are read up to `sample_text_chars` (policy; default 4,000).

Each suggestion shows its reason, e.g. *"name matches email"* or *"62 % of 1,000 sampled values
are valid IBANs"*. Sampling reads real values on the source; only the match counts are kept.

---

## 4. Methods

All methods are SQL expressions run on the source during COPY (the `ColumnExpr` hook in
`transform.go`), using functions the tool creates as temporary functions (`pg_temp`) in the
source session before the read-only snapshot starts (same approach as the key tables). No
extension is needed: hashing uses PostgreSQL's built-in `sha256()` with the Build key. The key is
loaded with COPY into a temporary table and joined into the copy query, so it never appears in
an SQL text, `pg_stat_activity` or the server log.

| Method | Effect | Options | On key columns |
|---|---|---|---|
| `fake_first_name`, `fake_last_name`, `fake_full_name` | name from dictionary | locale, `counter` | no |
| `fake_email` | `jan.devries37@example.invalid` (unique: hash part added) | locale, domain | no (see `key_hash`) |
| `fake_phone` | mobile number of the locale: NL `06-12345678`, DE `0171 2345678`, UK `07123 456789`, a locale file: its pattern (international form when the original starts with +) | locale | no |
| `fake_street`, `fake_house_number`, `fake_postcode`, `fake_city`, `fake_address` | realistic address parts (`counter`: not for house number and postcode) | locale, `locale_from`, `counter` | no |
| `fake_company` | company name: surname + trade word + legal form (the original's legal form is kept) | locale, `locale_from`, `counter` | no |
| `fake_username` | login (1.4.3), in the shape of the original: `jjansen`, `jan.jansen`, `j.jansen`, `jansen.j`; capitals stay capitals; a login like an email address gets `@example.invalid` | locale, `counter` | no |
| `fake_iban` | valid IBAN (mod-97) of the original's country (NL, DE, GB, or of a locale file), else of the locale | locale | no (see `key_map`) |
| `fake_bsn` | valid BSN (11-check) | – | no (see `key_map`) |
| `fake_national_id` | valid national ID of the locale: BSN (NL), Steuer-ID (DE), National Insurance number (UK, `AB 12 34 56 C`) | locale | no (see `key_map`) |
| `fake_ip` | IPv4/IPv6 in a documentation range | – | no |
| `partial` | `****1234` | keep_first, keep_last, mask char | no |
| `hash` | keyed hash, hex | length | no (see `key_hash`) |
| `type4type` | **Type4Type** (1.1.0): every character replaced by a random one of the same type: digit → digit, A–Z → A–Z, a–z → a–z, letters with accents → plain letter of the same case; spaces and punctuation stay (`AA11BB` → `EV68CS`, `Müller-Lüdenscheidt` → `Eouamo-Jqfsozjmtlsa`). Numbers: only the digits change, the same number of digits (`4711` → `2406`), sign, point, decimals, a leading `0.` and an exponent stay, and the value stays within the integer type. Not on JSON paths. Can produce duplicates (UNIQUE: use `key_map`) | – | no (see `key_map`) |
| `null` | NULL (not on NOT NULL columns) | – | no |
| `fixed` | a fixed value | value | no |
| `noise` | number ± x % | percent, round | no |
| `date_shift` | date ± up to n days (consistent per value) | days | no |
| `date_truncate` | keep year / year-month only | to | no |
| `shuffle` | real values, permuted between the copied rows | – | no |
| `scrub` | free text: emails, phone numbers, IBANs, BSNs etc. inside the text replaced by fake values | detectors | no |
| `lorem` | free text replaced by filler text of similar length | – | no |
| `json` | JSON/JSONB in one of three ways: **allowlist** (1.5.0, the default): only the listed paths are kept (`{"allow": ["$.id", "$.contact.country"]}`), every other string becomes filler text, every other number NULL, the structure stays; an empty list replaces every value. **All strings** (no options): keys like email or phone get their method, other strings are scrubbed, numbers under other keys stay (partial). **Paths**: only the listed paths are masked (`{"paths": {"$.contact.email": "fake_email"}}`; partial) | allow, or path → method | no |
| (arrays) | any method applies per element of an array column | – | no |
| **`key_map`** | **one-to-one mapping within the same format** (see section 6) | format | **yes** |
| **`key_hash`** | **long keyed hash, unique in practice** (see section 6) | length, email form | **yes** |
| `keep` / `not_sensitive` | no change (with reason) | reason | – |

Same input + same Build key → same output, in every table of that Build. Methods are a
registry in the code; new methods (and countries) can be added without changing the rest.

**Unique columns** keep their uniqueness: methods that can produce duplicates (e.g. `fake_email`)
add a short keyed hash part. Every PRIMARY KEY and UNIQUE constraint is validated in the target
after the load anyway: a duplicate would make the Build fail and roll back, never pass silently.

**Unique-safe masking** (1.4.3), on a single-column UNIQUE column (not a key column):

- Names, company, street, city, address and login (`fake_first_name`, `fake_last_name`,
  `fake_full_name`, `fake_company`, `fake_street`, `fake_city`, `fake_address`, `fake_username`):
  equal masked values are numbered within the copied table. The first keeps its value, the next
  get a number: before the legal form for a company ("Jansen Bouw 2 B.V."), attached for a login
  ("jjansen2"), else at the end ("Jan Jansen 2"), in the order of the original values. Generated
  names have no digits, so a numbered value never meets a plain one. With a length limit
  (`varchar(n)`) the groups are made on the value cut to leave room for " 999999"; a numbered value
  that does not fit is that stem with the number. Status: "column is UNIQUE: equal values get a
  number". These methods are kept on UNIQUE columns by the suggestion (before 1.4.3: `key_map`).
- Type4Type uses its one-to-one form (the format-preserving map of `key_map`): same length and
  character types, never a duplicate (the originals prove the format has room enough). Letters
  with accents stay as they are in this form. Status: "one-to-one: column is UNIQUE".
- Format-bound methods (BSN, IBAN, national ID, phone, postcode, IP, partial) keep `key_map`.
- Not seen as UNIQUE: composite UNIQUE keys, expression indexes (`lower(name)`) and partial
  indexes; use the counter there.

**Counter** (1.4.3, option `"counter": true` per rule, for the methods of the first point above
except house number and postcode): every value gets a number, at the same place as the numbering
("Jansen Bouw 0042 B.V.", "Jan Jansen 0042", "jjansen0042"), zero-padded to the digits of the
number of copied rows, in a random order fixed by the Build key (not the order of the originals,
which would tell their sort order). Every value unique, also on a column that is not UNIQUE. In
the method window "Add a counter (every value unique)", also in *Set method...*; the Method button
shows "+ counter", the audit report the option `counter`.

---

## 5. Locale in layers

1. Policy default (e.g. `NL`)
2. Per database (profile)
3. Per column (rule)
4. **Per row from the data**: `locale_from` names a country column in the same row
   (e.g. `addresses.country_code`); unknown or unsupported countries fall back to 3 → 1.

**Locales: NL, DE, UK and neutral** built in (chosen in the Masking tab, per column, or per row),
and any locale added with a locale file (below):

| | NL | DE | UK |
|---|---|---|---|
| Names | Dutch (incl. tussenvoegsels) | German | British |
| Street | Kerkstraat 12 | Hauptstraße 12 | 12 High Street |
| Postcode + town | 1234 AB Utrecht | 10115 Berlin | London SW1A 1AA |
| Phone | 06-12345678 | 0171 2345678 | 07123 456789 |
| National ID | BSN | Steuer-ID | National Insurance number |
| IBAN | NL… | DE… | GB… |

Neutral = `name_3f9a2c`, `user_3f9a2c@example.invalid`, etc.

BE was a built-in locale until 1.1.0 and has been removed: a profile or rule with locale `BE`
now copies those columns unmasked with "locale BE is not available" (listed as NOT masked; the
command line stops with exit code 2). Choose another locale, or add a `locales/BE.json`.
Belgian data is still *found* (content detectors for Belgian phone numbers, national register
numbers and plates; `+32` numbers in free text): it is masked with the methods of the chosen
locale. Under `key_map` Belgian IBANs and national register numbers keep their own format and
check, because that method keeps the format of the existing value.

`locale_from` recognises the spellings of the country in a country column that the locales list
as `aliases` (NL / NLD / Nederland / Netherlands, DE / DEU / Deutschland / Germany, UK / GB /
GBR / United Kingdom / England / Scotland / Wales, and those of locale files). Other values use
the column's locale.

Detection knows German, French and English column names too (`vorname`, `nachname`, `strasse`,
`plz`, `ort`, `geburtsdatum`, `prénom`, `nom_de_famille`, `rue`, `code_postal`, `ville`,
`rijksregisternummer`, `steuer_id`, `ni_number`, `kennzeichen`, `plaque`, …) and by content
Belgian, German and UK phone numbers, UK postcodes, the three national IDs (with their check) and
the three licence plate formats. Belgian (4 digits) and German (5 digits) postcodes are only
recognised by name: as content they look like ordinary numbers.

Free text (`scrub`): in locale DE or UK the phone numbers, addresses, postcodes and (DE)
national IDs of that country are replaced; numbers with a `+49`, `+44` or `+31` prefix always
get a number of their own country, `+32` numbers one of the locale; UK National Insurance numbers
and postcodes are replaced in every locale. An 11-digit number is only replaced when its check
digit is valid (so order numbers stay). A locale file can add its own patterns (below).

`key_map` on national IDs (format `national_id`, chosen automatically): a valid rijksregisternummer
maps to a valid one, a UK National Insurance number to a valid one, a Steuer-ID gets a valid
check digit (the rule that one digit occurs twice is not kept; `fake_national_id` produces fully
valid numbers); BSNs as before. Belgian IBANs keep their internal account check under `key_map`.

### Locale files (1.1.0)

The word lists of the locales, and new locales, are JSON files in `locales/` next to `policies/`
(one folder for the whole installation). The first time the program writes `NL.json`, `DE.json`
and `UK.json` there with the built-in lists; *Reload policy* reads the policy and the locale
files again; the command line reads them at every run. The program never depends on the files:
without a (valid) file NL, DE and UK use their built-in lists, and a new locale is not available.

**Changing a built-in locale** (NL, DE, UK): edit its lists (the `_help` line at the top says so). Their formats (phone, postcode, IBAN,
national ID with check digits) are built in and stay so; the file must keep
`"builtin_formats": true` and has no `formats`.

```json
{
  "version": 1, "code": "NL", "name": "Nederland", "builtin_formats": true,
  "aliases": ["NL", "NLD", "NETHERLANDS", "NEDERLAND", "HOLLAND"],
  "first_names": ["Jan", "Sanne", "…"], "last_names": ["de Vries", "Jansen", "…"],
  "streets": ["Kerkstraat", "…"], "cities": ["Utrecht", "…"],
  "company_words": ["Bouw", "ICT", "…"], "company_forms": ["B.V.", "V.O.F."],
  "bank_codes": ["ABNA", "INGB", "RABO", "…"]
}
```

`bank_codes` are used for fake IBANs (NL and UK: 4 capital letters, DE: the 8-digit
Bankleitzahl); `UK.json` also has `postcode_areas` (`SW`, `EH`, …). Email addresses are made from
the first and last names (accents removed).

**Adding a locale**: click **New locale...** in the Masking tab and give a code (2 or 3 capital
letters, e.g. `KE`) and a name (`Kenya`). The program writes `locales/KE.json` with placeholders
in every list (`Firstname1`, `Street1`, …), default formats (phone `0## ### ####`, postcode
`#####`, national ID `#########` without check) and a help text per part (fields starting with
`_` are ignored), reads the locales again (KE is in the list at once) and offers **Open file**.
Replace the placeholders with real values, adapt the formats, then *Reload policy*. Until then
KE produces values such as `Firstname3`. Do not copy `NL.json`, `DE.json` or `UK.json` for a new
locale: they have no formats section (the Log says so if you do). In patterns `#` is a digit,
`@` a capital letter and anything else is written as it is. A filled-in example:

```json
{
  "version": 1, "code": "FR", "name": "France",
  "aliases": ["FR", "FRA", "France", "Frankrijk", "Frankreich"],
  "first_names": ["Camille", "Léa", "Hugo"], "last_names": ["Martin", "Bernard", "Dubois"],
  "streets": ["Rue de la Paix", "Avenue Victor Hugo"], "cities": ["Paris", "Lyon", "Nantes"],
  "company_words": ["Conseil", "Transports"], "company_forms": ["SARL", "SAS", "SA"],
  "formats": {
    "phone": "06 ## ## ## ##",
    "phone_international": "+33 6 ## ## ## ##",
    "postcode": "#####",
    "house_number": "1-120",
    "address": "{number} {street}, {postcode} {city}",
    "iban": { "country": "FR", "banks": ["30004", "30003", "20041"], "bban": "{bank}#####@@@@@@####" },
    "national_id": { "pattern": "# ## ## ## ### ### ##", "check": "luhn" }
  },
  "scrub": [
    { "pattern": "\\m0[1-9](?: [0-9]{2}){4}\\M", "as": "fake_phone" }
  ]
}
```

| Part | Meaning |
|---|---|
| `phone`, `postcode` | required; `phone_international` is used when the original starts with `+` |
| `house_number` | a range, default `1-250` |
| `address` | `{street}`, `{number}`, `{postcode}`, `{city}` and text; default `{street} {number}, {postcode} {city}` |
| `iban` | country, optional bank codes (`{bank}` in `bban`) and the BBAN pattern; the IBAN check digits (mod-97) are always valid, a national check inside the BBAN (e.g. the French RIB key) is not made. Without `iban`: an NL IBAN |
| `national_id` | pattern and `check`: `none` (format only), `luhn` (last digit), `nl_bsn` (9 #, 11-check), `de_steuer_id` (11 #, last digit). Without it: a BSN. Another check needs code |
| `scrub` | optional: PostgreSQL regular expressions that free text is also searched for in this locale; every match is replaced by the method in `as` (`fake_phone`, `fake_postcode`, `fake_national_id`, `fake_iban`, `fake_email`, `fake_street`, `fake_city`, `fake_full_name`, `fake_ip`, `partial`, `hash`, `type4type`). The whole match is replaced, so match only the value. A pattern PostgreSQL cannot read stops the Build at the start with the file and pattern number |

A file with an error (invalid JSON, an empty list, a wrong pattern, an unknown check, a file name
that does not match the code) is not used; the Log says why. The audit report lists every locale
with where it came from (`Locales: NL file 3fa2c1…, DE built-in, UK file 9b0e44…, FR file …`;
`{{locales}}` in a template), so a changed file is visible. A changed locale file is not a policy
change: the rules stay, only the generated values differ.

---

## 6. Key columns (key-safe methods only)

A key column is part of a primary key, of a unique key used by a foreign key, or of a foreign
key (real or virtual). Only key-safe methods are allowed there; all others are blocked with an
explanation.

- **`key_map` – one-to-one mapping within the same format** (format-preserving encryption):
  a keyed permutation of the value space, built as a Feistel network on `sha256()` with the
  Build key. Every value maps to exactly one other value of the same format and length; two
  different values never map to the same one. For a BSN the permutation runs over valid BSNs
  only (cycle walking), so the 11-check stays valid. Used for natural keys of fixed format:
  BSN, customer/policy numbers, IBAN.
- **`key_hash` – long keyed hash**: e.g. 24 hex characters (96 bits) of `sha256(key ‖ value)`,
  optionally shaped as an email (`u_<hash>@example.invalid`). Duplicates are practically
  impossible; the tool checks that the result fits the column length and refuses otherwise.
  Used for long text keys such as an email used as login key.
- **Technical surrogate keys** (`id integer`, identity) are not masked: they contain no
  personal data.

**As built (M3):**

- `key_map` is a keyed permutation (alternating Feistel network, 6 rounds of `sha256` with the
  Build key, cycle walking) over all values of the same *shape*: digits stay digits, A–Z stay
  A–Z, a–z stay a–z, every other character stays where it is, so the length never changes
  (`E01000` → `K40284`). On number columns a leading non-zero digit stays non-zero.
  - Format `bsn` (automatic for columns detected as BSN): valid BSNs map to valid BSNs; other
    9-digit values map to 9-digit values that are not valid BSNs.
  - Format `iban` (automatic for IBAN): the country stays, the BBAN is mapped, the check digits
    are recomputed (an invalid IBAN stays invalid, so the map remains one-to-one), spaces stay.
  - Option `format` in the rule overrides the automatic choice (`bsn`, `iban`, `generic`).
- `key_hash`: `length` hex characters (default 24, 16–64); as an email address
  (`u_<hash>@example.invalid`) for columns detected as email, or with option `form: "email"`.
- **Key groups**: columns linked by real or virtual FKs (per column of composite keys, also
  through several levels, e.g. `vehicles.driver_bsn → employees.bsn → persons.bsn`) form one
  group. A key rule on any member masks the whole group; the others show *masked via <column>*
  (the primary key leads when it has the rule). A member's own non-key rule is replaced (noted).
- The whole group stays **unmasked, with a warning**, when members have different key rules or
  one member is *kept*, or when the method does not fit one member (e.g. a 24-character hash in
  a `char(9)` column, or `key_map` on a timestamp).
- Speed per value (sandbox): BSN ~16 µs, a 6-character code ~16 µs, IBAN ~39 µs, key hash ~3 µs.
- Accented and other non-ASCII letters are not mapped (they stay as they are).

**References follow automatically**: when a key column is masked, the same method is applied to
every column that refers to it (real and virtual foreign keys, also composite ones per column).
Because the same function with the same Build key runs everywhere, references stay intact.
The Masking tab shows these follow-up columns as "masked via <key column>".

The selection (which rows are copied) always works on the original values; masking is applied
only while copying.

---

## 7. Screens

**New tab "Masking"** (between Relationships and Preview):

```
┌ Masking ───────────────────────────────────────────────────────────────────────┐
│ Policy: default.json  Locale: [NL ▾] [Detect] [Apply suggestions] [Preview]      │
│                                       [Reload policy] [New locale...]           │
│ Table.column            Type     Detected       Method          Locale  Status    │
│ customers.email         text     email (name)   [fake_email  ▾] NL      masked    │
│ customers.id            integer  –              –               –       key (id)  │
│ citizens.bsn            char(9)  bsn (11-check) [key_map     ▾] –       key, map  │
│ permits.citizen_bsn     char(9)  via citizens.bsn                        follows   │
│ notes.body              text     free text      [– none –    ▾]         ⚠ no rule │
│ employees.salary        numeric  salary (name)  [keep        ▾]         kept: …   │
└────────────────────────────────────────────────────────────────────────────────┘
```

- Method choices per column are limited to what fits the type (and to key-safe methods on keys).
- **Detect** runs the name and content detectors (read-only sample on the source).
- **Preview** shows a few rows per masked column: original next to masked (with a preview key,
  so the values differ from the Build). The originals are shown on the DBA's screen only.
- Summary line: *"23 columns masked · 4 key columns mapped · 3 sensitive-looking without rule"*.
- **Apply suggestions** gives every sensitive-looking column without a rule the policy's method
  (or the fallback method, §2). **Reload policy** reads the policy and the locale files again.
  **New locale...** writes a new locale file (§5). The locale list holds NL, DE, UK, the
  locales of locale files and neutral. Long method names are shortened on the Method button
  ("Type4Type", "Fake national ID"); the method list and the Status column show the full name.

**Build**: the confirmation shows the masking summary and the warnings; the Log lists them.

---

## 8. Audit report

Written for every Build next to the profiles (`audit/`), as text (`.txt`), Markdown (`.md`, the
same report with tables, for documentation), PDF (`.pdf`, made from the `.md`, A4, page numbers)
and JSON (`.json`):

- date/time, source and target, seed, rows copied, policy name and a fingerprint of the policy,
  the date of the last content detection (or a warning that it was never run);
- **masking per method**: number of columns and rows per method;
- per masked column: method, locale, **options as applied, including the defaults** (e.g.
  `date_truncate` → `to: year`, `fake_email` → `domain: example.invalid, hash_chars: 6`), rows,
  "follows <column>" for key-group members; JSON paths listed one per line;
- **key groups**: each leading key column with the columns masked together with it (references
  between them stay consistent);
- **rule set, no rows copied**: columns with a rule in tables that are empty in this Build;
- sensitive-looking columns **not masked**, kept by the DBA, or marked not sensitive, with the
  reason;
- the **release check** (1.5.0, section 11): "passed", or the problems, who built anyway and the
  reason; **partially masked** columns (scrub, JSON without an allowlist) are counted and
  marked apart from fully masked ones;
- source and target identity (cluster and database) and objects in other schemas that were
  dropped with the target, with who accepted it and why;
- the Build context: every table with its class (driving tables with their percentage) and the
  rows copied, and the virtual foreign keys used (with their orphan setting);
- **time breakdown**: the total and each part (selection, structure, data copy, keys / indexes /
  views, analyze, owners) with its share, the selection phases, the data copy per table (rows,
  time, rows per second, masked columns; slowest first), the 15 slowest selection steps (with the
  query plan of each step of 5 seconds or more) and the 15 slowest keys / indexes / foreign keys;
- the Build key and data values are never written anywhere.

**Several schemas.** Key groups are formed over the FKs between all selected schemas, so a key
masked in one schema keeps matching its references in the others. A UNIQUE column whose policy
method can produce duplicates (e.g. `partial` on a licence plate) gets *Key: one-to-one map* as
suggestion, so the Build cannot fail on a duplicate.

**Own layout for the Markdown report.** If `audit/template.md` exists, the `.md` report is written
from it instead of the standard layout, and so is the `.pdf` (the `.txt` and `.json` are unchanged). The template is
plain Markdown/HTML: `{{name}}` is replaced by a section (`{{info}}`, `{{summary}}`,
`{{masked_columns}}`, `{{time_breakdown}}`, ...) or a single value (`{{schema}}`, `{{date}}`,
`{{not_masked_count}}`, `{{source_identity}}`, `{{target_identity}}`, `{{external_dropped}}`,
`{{release_check}}`, `{{partial_count}}`, `{{diagnostic_log}}`, `{{profile_saved}}`,
`{{source_connection}}`, `{{target_connection}}`, `{{logins}}`, ...), and the section `{{definition_review}}`
(1.5.0: copied definitions that still mention the source schema or build SQL at run time);
unknown names stay as they are; placeholders inside HTML comments
are not replaced. A logo is an image file in `audit/` (PNG, JPEG or GIF), e.g. `![Logo](logo.png)` or
`<img src="logo.png" width="180">`; it appears in the PDF too. An image that cannot be read
is left out of the PDF and noted in the log. Colours: a line
`<!-- pdf-style: section=1E2A3A accent=E8A020 table-head=1E2A3A stripe=EEF1F4 ... -->` in the
template sets the colours of the PDF (hex, as in PowerPoint; the names are listed in
`template_example.md`); without it the PDF is black, white and grey. A package brings the logo and template it was built
with and copies them to the audit folder the first time (see [Building: packages](../developer/building.md#packages-macos-windows-linux)). The PDF uses the standard PDF
fonts (no extra software needed); characters they lack are replaced (`→` becomes `->`).
`audit/template_example.md` lists every placeholder; copy it to `template.md` and edit it.

## 9. Build stages

1. **M1 – Policy, detection, Masking tab**: policy file, name + content detectors (NL), rules in
   the profile, warnings — nothing is masked yet.
2. **M2 – Masking engine + NL methods** (built): temporary SQL functions, Build key, fake values,
   partial / hash / null / fixed / noise / date methods, `locale_from`; applied in the Build;
   audit report.
3. **M3 – Key columns** (built): `key_map` (incl. BSN / IBAN), `key_hash`, automatic follow-up on
   all referring columns (real, virtual, composite).
4. **M4 – Free text, JSON, arrays, shuffle** (built): `scrub`, `lorem`, JSON paths, per-element
   arrays, `shuffle`.

   As built:
   - `scrub` finds by pattern and replaces with the same fake functions as for columns (so an
     email in a text gets the same fake address as that email in a column): email addresses,
     IBANs, 16-digit card numbers (`**** **** **** 1234`), IPv4 addresses, 9-digit numbers (BSN),
     NL phone numbers (`06-…`, `+31 …`, landlines), Dutch street + house number
     (`…straat 12`, `…weg 3a`, …) and postcode with the city after it. Names without a pattern
     ("this is Jan de Vries") are **not** found: use `lorem` when that matters.
   - `lorem`: filler text of about the same length.
   - `json` (json and jsonb): without options every string is handled: keys that the policy's
     name detectors recognise get their category's method (`email` → fake email, `phone` → fake
     phone, `bsn` → fake BSN, also for numbers), all other strings are scrubbed; other numbers,
     booleans and the structure stay. With option `paths` only those paths are masked, e.g.
     `{"paths": {"$.contact.email": "fake_email", "$.notes": "scrub"}}` (a path to an object or
     array masks all strings below it).
   - Arrays: the method is applied per element (order, NULL and empty arrays stay); `null`,
     `fixed` and `shuffle` work on the whole array.
   - `shuffle`: the real values are permuted between the copied rows of the table (a keyed
     random order of the primary key; every value moves to another row, the set of values stays
     the same, so UNIQUE and NOT NULL hold). Several shuffled columns of one table move together.
   - Detection: JSON columns whose sampled documents hold personal data (category `json_pii`,
     method `json`), and text columns where at least 30 % of the values *contain* an email
     address, phone number or IBAN (category `free_text`).
   - Speed per value (sandbox): scrub ~72 µs for a text with personal data, ~1 µs without digits
     or `@`; lorem ~16 µs; json ~35 µs for a small document such as `customer_contacts.details`
     (1.1.0; was ~220 µs: the method of each JSON key is now looked up once per Build and
     remembered, instead of testing every key of every document against the name patterns).
   - Categories that an existing policy file does not mention (such as `json_pii`) get the
     built-in default method.
5. **M5 – Preview and tests** (built): masking preview; tests on Nibble and on a test schema with
   all data kinds: every rule applied, PK / UNIQUE / FK still valid, **no original value of a
   masked column present in the target**, same results with the same Build key, speed at 10 million.

   As built:
   - **Preview** (Masking tab): for the masked columns in the list (use the filter to pick a
     table), 5 rows per column, original next to masked, read-only from the first 200 rows of the
     source. It uses its own random key, so the values differ from every Build; the originals are
     shown on the DBA's screen only and are not stored or logged.
   - Test on Nibble secure, 2.5 million rows, 1.29 million copied (sandbox, 2 cores), all 37
     suggested rules: build OK, row counts equal, PK / UNIQUE / FK valid; per masked column the
     share of rows that still hold the original value is 0 %, except dictionary picks that hit
     the same name by chance (last names ~3 %) and texts without personal data (scrub leaves
     them as they are); in 55,040 JSON documents and 46,068 free texts no original email, phone
     number or IBAN is left; same key → same result, another key → different result.
   - Speed: data copy 4.0 s unmasked, 18.6 s masked. The expensive columns are `json` in auto
     mode (~80 µs per document), `scrub` on texts that do contain personal data (~80 µs) and key
     columns (~16 µs). Texts without personal data cost ~3 µs with scrub (a cheap test first).
   - After the 10-million test: scrub collects its matches without a query (`regexp_substr`,
     PostgreSQL 15+), about 17 % faster on texts with personal data (one combined pattern for
     all kinds was tried and was much slower).
   - JSON paths in the Masking tab: the method dialog of a JSON column has a paths box
     (`$.contact.email = fake_email`, one per line; empty = all strings) and *Fill from Detect*,
     which proposes the paths where Detect found personal data, with the policy's method for
     what was found there (stored in the profile with the detection results). Paths inside an
     array are proposed as the array itself (all strings below it are scrubbed). A number at a
     path stays a number.
   - For large JSON columns, `paths` mode is about 6× faster than auto mode (~13 µs per document
     for two paths): set it in the profile, e.g.
     `"customer_contacts.details": {"method": "json", "options": {"paths": {"$.contact.email": "fake_email", "$.contact.phone": "fake_phone"}}}`.

---

## 10. Limits and open points

- Masking runs during COPY, so it adds CPU time on the source; measured in M5 at 10 million.
  First measurements (sandbox, per value): fake first name ~1.5 µs, IBAN ~2.6 µs, partial
  ~3.8 µs, email ~5.4 µs. The small functions are written so PostgreSQL can inline them.
- `partial` masks ASCII letters and digits; other characters (separators, accented letters) stay.
- IBANs are generated for NL, DE, GB and the countries of locale files; BSNs in NL format.
- Sampling for detection reads real values on the source (read-only, nothing stored).
- Content detection cannot find everything (e.g. names in free text without a pattern);
  `scrub` handles patterns, `lorem` replaces everything.
- `scrub` is best effort and partly locale-bound (deliberately, decided 2026-11-18): Dutch street
  and postcode patterns are only used in locale NL (so "Kerkstraat 12, 1234 AB Utrecht" stays
  in a DE or UK text), and German and UK local phone numbers are only found in their own locale
  (in an NL text only with +49 / +44). Found in every locale: email, IBAN, card, IP, BSN, Dutch
  phone numbers, +31/+32/+49/+44 numbers, UK postcodes and NI numbers. When a free-text column
  is sensitive, the DBA chooses a stricter method (`lorem`, `null`).
- Other countries: a locale file (§5); a new national ID check needs code.
- Key masking of numeric surrogate keys is deliberately not supported.
- Many numbered company names: the NL locale has 12 trade words, so with thousands of companies
  many names get a number (43% of 5,000 in a test); a longer list in the locale file helps.

---

## 11. Release check and strict privacy mode (1.5.0)

From the code review of December 2026 (SEC-001, DATA-001, DATA-002). Principle: the DBA is in
charge; nothing is decided silently.

**One release check** for the window and the command line (`release.go`), before every Build:

- a sensitive-looking column without a rule;
- a rule that cannot be applied (type, unknown method, missing locale, key group conflict);
- *Keep* without a reason (Keep with a reason is the DBA's documented decision, not a problem);
- the masking policy changed since the profile was saved, or a saved profile that does not
  record its policy (review the changes and save the profile);
- a warning only: content detection never ran.

**Window:** the Masking tab shows the outcome ("release check: passed" or "⚠ release check: N
problem(s)"). With problems, the Build confirmation lists them; *Fix first* goes to the Masking
tab, *Build* only goes ahead with a typed reason. The reason, the OS user and the problems go into
the Log and the audit report (*Release check*). **Command line:** stops (exit code 2, or 3 for the
policy), as nobody is there to give a reason; the DBA decides beforehand in the window.

**Strict privacy mode** (`"strict_privacy": true` in the policy, so for the whole organisation)
adds to the release check:

- content detection must have run, and no column of a copied table may be new or have another
  type since (the profile keeps the columns and types of the last Detect, `detected_columns`);
- every column of a copied table needs an explicit decision: a method, *Keep* with a reason, or
  *Not sensitive* (keys too). *Set method...* with *Only columns without a rule* gives the rest of
  a filter one decision at once;
- partial masking (`scrub`, JSON without an allowlist) needs a reason (in the method window);
- **possibly sensitive**: a content detector hit below its share (e.g. 10 of 100 emails, below
  30 %) but at least the policy's floor (`possibly_sensitive_floor`, default 3 values and 1 %)
  marks the column "possibly <category>"; it then needs a decision like any sensitive-looking
  column. Outside strict mode such columns are not marked.

Detection supports the DBA's classification; it does not prove that a data set is safe. The
audit report says which mode was used and what the check found.

