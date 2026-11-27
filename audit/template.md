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
    {{source_server}}        the source server as it reports itself, e.g. PostgreSQL 18.6
    {{source_indexes}}       temporary source indexes of this run ("none" or the list)
    {{build_time}}           2026-11-13 14:52:41 CET {{date}}           2026-11-13
    {{seed}}                 seed                    {{rows_copied}}    rows copied, e.g. 9,876,543
    {{policy}}               policy name             {{policy_fingerprint}}
    {{locale}}               masking locale          {{build_key}}      how the key was made (never the key)
    {{locales}}              where the locales came from, e.g. NL file 3fa2c1, DE built-in
    {{os_user}}              the operating-system user who ran the Build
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
  - Colours of the PDF: the "pdf-style" line below sets them as name=RRGGBB
    (hex, as in PowerPoint). Remove the line for a black, white and grey PDF.
      text             body text                heading          # and ### headings
      accent           bar under the title, quote bar and ### headings
      section          ## headings as a coloured band (section-text: its text)
      table-head       table header (table-head-text: its text)
      stripe           every other table row    lines            table lines
      quote-fill       background of a > block  muted            page footer
    The colours below are those of the Nibble IT presentation template:
    navy 1E2A3A, amber E8A020, light grey EEF1F4, line grey D4DAE2, muted 6B7A8D.
    The PDF uses Helvetica (a standard PDF font), close to Calibri.

  Leave a section out to drop it from the report; move it to change the order.
-->

<!-- pdf-style: text=1E2A3A heading=1E2A3A accent=E8A020 section=1E2A3A section-text=FFFFFF table-head=1E2A3A table-head-text=FFFFFF stripe=EEF1F4 lines=D4DAE2 quote-fill=EEF1F4 muted=6B7A8D -->

![Nibble-IT](logo.png)

**MASKING AUDIT  ·  NIBBLE IT**

# Test data masking report — {{schema}}

*Derived from `{{source_schema}}` · {{date}} · Confidential*

This report documents how the test schema `{{schema}}` was derived from
`{{source_schema}}` and how personal data was masked. It contains no data
values and not the Build key.

## At a glance

| Key figure | Value |
| --- | --- |
| Rows copied | **{{rows_copied}}** |
| Columns masked | **{{masked_count}}** |
| Sensitive-looking, NOT masked | **{{not_masked_count}}** |
| Build time | {{total_time}} |

> **Release check:** sensitive-looking columns NOT masked: **{{not_masked_count}}**.
> This must be 0 before the schema is handed out; otherwise see the section below.

## Build details

{{info}}

{{summary}}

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

### Appendix

{{tables}}

{{virtual_fks}}

{{time_breakdown}}

{{footer}}
