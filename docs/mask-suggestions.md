# Review suggested masks

Lazydb checks **output column names** locally for CPF, email and phone
fields. It never samples cell values to make a suggestion or sends them to
a detection service. Suggestions are optional. [Profile rules](masking.md#require-masks-on-a-saved-profile)
and [preset masks](report-presets.md) always apply to their saved reports.

## CLI

Run `--suggest-masks` with `render`, `report`, `report preview` or `report run`.
The review prints indexes and reasons without rows, raw labels or output
files. It also works with zero rows. For example, review a CSV header offline.

```sh
printf 'id,clienteCPF,email,email,phone_count,handle [pii]\n' |
  lazydb render --input csv --mask email --suggest-masks --json
```

```json
{"masked_columns":[2,3],"suggestions":[{"index":1,"reason":"cpf"},{"index":5,"reason":"annotation"}]}
```

Indexes start at **zero**, as in the [file receipt](receipts.md).
`masked_columns` covers all existing masks, including both occurrences
of `email`. Each remaining candidate has an `index` and a `reason` of
`cpf`, `email`, `phone` or `annotation`. Either list can be empty.

Use `--mask LABEL` to accept specific labels or include columns the rules
missed. It matches all occurrences and fails if a label disappears. Use
`--mask-suggested` to select **all matches on the current invocation**.
Repeat the same input, target, parameters and mask options for each preview
and export. This example reviews and exports a synthetic result.

```sh
sql='SELECT id, customer_id AS cpf, NULL AS telefone, status FROM orders ORDER BY id'
lazydb --demo report "$sql" --suggest-masks --json
lazydb --demo report "$sql" --mask-suggested --csv reviewed.csv --json
```

Check that `metadata.masked_columns` is `[1,2]` before sharing. SQL NULL
stays NULL. Every other selected cell becomes `[REDACTED]`. Review and
export are separate reads. Labels can change and a fresh scan can match
nothing. Use explicit masks for fields that must always be present.

- `render` validates the complete supplied input offline. A live report
  review **executes the read-only query** to obtain column metadata. The
  database can still do substantial work. Use a reviewed query and the
  usual timeout. A saved preview or preset requires an explicit target.
- Omit file destinations, charts, `--interactive`, `--limit` and
  `--mask-suggested` during review. Neither suggestion flag works with
  `--dry-run`, which cannot inspect result columns.

## Terminal browser

In a [grid export](exports.md), **F4** marks suggestions such as
`[phone?]`. Press **Space** to toggle one field, or **a** to mask every
suggestion in the current field list. The final review also shows reasons
for remaining suggestions and accepts **a** or **F4**. **Ctrl+Y** saves
the reviewed selection. Hidden fields participate only when **F3** includes
them. The review and receipt use original, **one-based** field numbers,
so you can distinguish duplicates after reordering.

In [Saved reports](browser-reports.md), press **e** after the sample to
see suggestions. Press **a** to add all suggested labels to **Masks** and
review a new preview, or **Tab** to edit the labels yourself. Confirm the
preview and export separately. Use simple aliases without commas or control
characters in this form. The initial sample can show unmasked data.

## What can go wrong

- The rules recognize common English and Portuguese forms, including
  `customerEmail`, `E-mail`, `CPF_do_cliente`, `telefone` and `celular`.
  They ignore case, accents and common separators. A matching label can
  describe harmless data, such as a device category named `mobile`.
- Labels like `microphone`, `email_verified` and `phone_count` are skipped.
  Abbreviations, unusual qualifiers, generic names, free text and nested
  JSON may conceal personal data. An empty list gives no safety guarantee.
- To flag an unusual field, end its output label with `[pii]`,
  `[sensitive]` or `[sensível]`, for example `AS "handle [pii]"`.
  This annotation remains part of the header and requires explicit acceptance.
  Changing an alias can break a required label match. Keep sensitive text
  out of headers, SQL literals used as headings, file names and titles.
