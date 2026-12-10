import { useLang } from "../../i18n";
import { formatDateTime, formatLogTime } from "../../lib/format";

/**
 * A moment in a log, to the second, with the exact time as its tooltip. A
 * dash when there is none. `brief`, for log lists, leaves out the current year.
 */
export function LogTime({ iso, brief }: { iso: string | null | undefined; brief?: boolean }) {
  const lang = useLang();
  if (!iso) return <>—</>;
  return (
    <time dateTime={iso} title={iso}>
      {brief ? formatLogTime(lang, iso) : formatDateTime(lang, iso, true)}
    </time>
  );
}
