# Shared synthetic responses for provider executables.
if read -r input; then exit 1; fi
printf 'do_not_emit provider diagnostic\n' >&2
case "$LAZYDB_FAKE_MODE" in
    locked|denied) printf '%s' "$LAZYDB_FAKE_VALUE"; exit 1 ;;
    slow) exec /bin/sleep 30 ;;
    flood) while :; do printf 'do_not_emit%1000s' x; done ;;
    *) printf '%s' "$LAZYDB_FAKE_VALUE" ;;
esac
