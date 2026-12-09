import { useLang } from "../../i18n";
import { formatDateTime } from "../../lib/format";

/** A moment in a log, to the second, with the exact time as its tooltip. A dash when there is none. */
export function LogTime({ iso }: { iso: string | null | undefined }) {
  const lang = useLang();
  if (!iso) return <>—</>;
  return (
    <time dateTime={iso} title={iso}>
      {formatDateTime(lang, iso, true)}
    </time>
  );
}
