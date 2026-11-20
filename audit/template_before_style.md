<!--
  pgTestBuilder report template (example)
  ========================================

  HOW TO USE
  - Copy this file to  template.md  in the same audit folder.
    From then on every Build writes its .md report from template.md.
    Remove or rename template.md to go back to the standard layout.
  - The .txt and .json reports are never affected.
  - Edit freely: any Markdown or HTML you write here is copied as is.
  - {{name}} is replaced by a part of the report. A name the tool does not
    know stays in the report unchanged, so a typo is easy to spot.
  - Placeholders inside HTML comments (like this block) are NOT replaced.
    The comment is copied to the report, but Markdown viewers do not show it.
    Delete it when you no longer need it.

  LOGO
  - Put the image next to the reports (in this audit folder), for example
    logo.png, and refer to it by file name:  ![Nibble-IT](logo.png)
  - Or with HTML, to control the size:
    <img src="logo.png" alt="Nibble-IT" width="180">

  SINGLE VALUES (fit inside a sentence or table cell)
    {{schema}}               target schema           {{source_schema}}  source schema
    {{source}} / {{target}}  connections (user@host:port/db)
    {{build_time}}           2026-11-13 14:52:41 CET {{date}}           2026-11-13
    {{seed}}                 seed                    {{rows_copied}}    rows copied, e.g. 9,876,543
    {{policy}}               policy name             {{policy_fingerprint}}
    {{locale}}               masking locale          {{build_key}}      how the key was made (never the key)
    {{detect}}               content detection status
    {{masked_count}} {{kept_count}} {{not_sensitive_count}} {{not_masked_count}}
    {{table_count}}          number of tables
    {{total_time}}           total Build time

  SECTIONS (whole blocks, each with its own "##" heading, as in the standard report)
    {{title}}               "# Masking audit: <schema>"
    {{info}}                the Build / Source / Target / Seed / ... table
    {{summary}}             the one-line summary of masked / kept / NOT masked
    {{time_breakdown}}      time per part, selection phases, copy per table,
                            slowest steps with query plans
    {{masking_per_method}}
    {{masked_columns}}      incl. the JSON paths per column
    {{key_groups}}
    {{rule_no_rows}}        masking rule set, but no rows copied
    {{not_masked}}          sensitive-looking columns that were NOT masked
    {{kept}}                kept by the DBA
    {{not_sensitive}}       marked not sensitive by the DBA
    {{tables}}
    {{virtual_fks}}
    {{footer}}              "Written by pgTestBuilder ..." line

  PDF
  - The .pdf is made from the same template, so the logo and layout appear there too.

  Leave a section out to drop it from the report; move it to change the order.
-->

![Nibble-IT](logo.png)

# Test data masking report — {{schema}}

**Nibble-IT** · Confidential · {{date}}

This report documents how the test schema `{{schema}}` was derived from
`{{source_schema}}` and how personal data was masked. It contains no data
values and not the Build key.

{{info}}

{{summary}}

> **Release check:** sensitive-looking columns NOT masked: **{{not_masked_count}}**.
> This must be 0 before the schema is handed out; otherwise see the section below.

{{not_masked}}

{{masked_columns}}

{{masking_per_method}}

{{key_groups}}

{{rule_no_rows}}

{{kept}}

{{not_sensitive}}

## Approval

| Role | Name | Date | Signature |
| --- | --- | --- | --- |
| Prepared by (DBA) | | | |
| Approved by (Privacy officer) | | | |

## Appendix

{{tables}}

{{virtual_fks}}

{{time_breakdown}}

{{footer}}
