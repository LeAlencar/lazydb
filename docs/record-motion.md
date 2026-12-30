# Moving between related records

Try the built-in, read-only demo from a source checkout.

```sh
go run ./cmd/lazydb --demo
```

1. Press **j** then **l** to select order 102’s `customer_id`.
2. Press **o** to visit João. Watch the right arrow in the table header.
3. Press **O** then **Enter** to see orders 102 and 107. Press **j** immediately to select 107.
4. Press **Backspace** twice. The arrow moves left as you return to João and then to the original cell on order 102.

The arrow uses spare header space for 140 ms after the page arrives. The
grid and cursor are ready immediately. Input or resizing stops the animation.
Background tabs stay still. Set `LAZYDB_REDUCE_MOTION=1` or enable
`appearance.reduced_motion` to skip the arrow. See [panel and record
feedback](motion.md) for other static modes and a reproducible frame trace.

Backspace reloads the saved page once. lazydb looks for the original primary
key on that page, even if the row changed position. Without a complete key,
it compares all field values. Identical rows without keys are indistinguishable.
If the record or column is gone, lazydb shows a message. Press **r** to
reload the current page. The transition never requests extra rows or pages.
