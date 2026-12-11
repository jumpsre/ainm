import { useId, useState, type CompositionEvent, type FocusEvent, type ReactNode } from "react";
import { useT } from "../../i18n";
import { Icon } from "../../layout/icons";
import { useWide } from "../../lib/useMediaQuery";
import { Button, Dialog, SelectField, TextField, cn } from "../ui";

export type FilterOption = { value: string; label: string; group?: string };

/** Ties a text box to its filter (`useListFilters().bind`): leaving it, and an input method composing in it. */
export type InputBind = {
  onBlur?: (e: FocusEvent<HTMLInputElement>) => void;
  onCompositionStart?: () => void;
  onCompositionEnd?: (e: CompositionEvent<HTMLInputElement>) => void;
};

/**
 * One filter of a list: a drop-down, or with `text` a short text box (such as
 * a country code). `initial` is the value that filters nothing, empty by default.
 */
export type Filter = {
  key: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  options?: FilterOption[];
  text?: { placeholder: string; maxLength: number };
  bind?: InputBind;
  initial?: string;
  /**
   * How the phone's panel shows the options: a drop-down by default, a row
   * of pill-shaped choices ("chips"), or equal buttons side by side ("segments")
   * for a few short ones. On a wide screen it is always a drop-down.
   */
  display?: "chips" | "segments";
};

const isActive = (f: Filter) => f.value !== (f.initial ?? "");

/** The options of a select, under their group headings when they have any. */
function Options({ options }: { options: FilterOption[] }) {
  const groups: Array<{ name: string | undefined; items: FilterOption[] }> = [];
  for (const o of options) {
    const last = groups[groups.length - 1];
    if (last && last.name === o.group) last.items.push(o);
    else groups.push({ name: o.group, items: [o] });
  }
  return (
    <>
      {groups.map((g, i) =>
        g.name ? (
          <optgroup key={`${g.name}-${i}`} label={g.name}>
            {g.items.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </optgroup>
        ) : (
          g.items.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))
        ),
      )}
    </>
  );
}

/**
 * A drop-down filter with its label inside the box ("Status: All"), as wide
 * as it needs and at least 140px. It stands out while it filters something
 * (docs/design/10-ui-ux.md 4.2.2).
 */
export function FilterSelect({ filter }: { filter: Filter }) {
  const t = useT();
  const id = useId();
  const active = isActive(filter);
  return (
    <div
      className={cn(
        "relative flex min-h-11 min-w-35 items-center gap-1 rounded-md border pl-3 text-sm focus-within:outline-2 focus-within:outline-(--color-primary)",
        filter.text ? "pr-3" : "pr-8",
        active
          ? "border-(--color-primary) bg-(--tint-primary)"
          : "border-(--color-border) bg-(--color-surface)",
      )}
    >
      <label htmlFor={id} className="whitespace-nowrap text-(--color-fg-muted)">
        {t("filter.label", { label: filter.label })}
      </label>
      {filter.text ? (
        <input
          id={id}
          // Named by the label alone, without the colon shown with it.
          aria-label={filter.label}
          value={filter.value}
          placeholder={filter.text.placeholder}
          maxLength={filter.text.maxLength}
          onChange={(e) => filter.onChange(e.target.value)}
          {...filter.bind}
          className={cn(
            "min-h-11 w-12 min-w-0 flex-1 border-0 bg-transparent text-sm outline-none placeholder:text-(--color-fg-muted)",
            active
              ? "font-semibold text-(--on-tint-primary)"
              : "text-(--color-fg)",
          )}
        />
      ) : null}
      {filter.text ? null : (
        <select
          id={id}
          // Named by the label alone, without the colon shown with it.
          aria-label={filter.label}
          value={filter.value}
          onChange={(e) => filter.onChange(e.target.value)}
          className={cn(
            // As wide as the option chosen, not the longest one, where the browser can (docs/plan/M3k-plan.md 2.10).
            "field-sizing-content min-h-11 min-w-0 flex-1 cursor-pointer appearance-none border-0 bg-transparent text-sm outline-none",
            active
              ? "font-semibold text-(--on-tint-primary)"
              : "text-(--color-fg)",
          )}
        >
          <Options options={filter.options ?? []} />
        </select>
      )}
      {filter.text ? null : (
        <span className="pointer-events-none absolute right-3 flex text-(--color-fg-muted)">
          <Icon name="chevronDown" size={14} />
        </span>
      )}
    </div>
  );
}

export type Search = {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  error?: string;
  /** What is wrong with a value, for the phone's panel to say as it is typed, before it applies. */
  validate?: (value: string) => string | undefined;
  /** How the value reads in its tag on a phone, such as the start of a long ID. */
  tagValue?: (value: string) => string;
  maxLength?: number;
  bind?: InputBind;
};

/** The search box of a list: an icon instead of a visible label; up to 280px wide, narrower when the row needs the room, or the whole row on a phone. */
export function SearchBox({ search, wide }: { search: Search; wide: boolean }) {
  const errorId = useId();
  return (
    <div className={cn("flex flex-col gap-1", wide ? "max-w-70 min-w-50 flex-1 basis-50" : "w-full")}>
      <div className="relative flex items-center">
        <span className="pointer-events-none absolute left-3 flex text-(--color-fg-muted)">
          <Icon name="search" size={16} />
        </span>
        <input
          type="search"
          aria-label={search.label}
          value={search.value}
          placeholder={search.placeholder}
          maxLength={search.maxLength ?? 100}
          onChange={(e) => search.onChange(e.target.value)}
          {...search.bind}
          aria-invalid={search.error ? true : undefined}
          aria-describedby={search.error ? errorId : undefined}
          className="min-h-11 w-full rounded-sm border border-(--color-border) bg-(--color-surface) pr-3 pl-8 text-sm text-(--color-fg) placeholder:text-(--color-fg-muted) aria-invalid:border-(--color-danger)"
        />
      </div>
      {search.error ? (
        <p
          id={errorId}
          role="alert"
          className="m-0 text-xs text-(--color-danger)"
        >
          {search.error}
        </p>
      ) : null}
    </div>
  );
}

/** One filter in the phone's panel as a group of choices, one of them picked; the arrow keys move between them. */
function ChoiceGroup({ filter, value, onChange }: { filter: Filter; value: string; onChange: (value: string) => void }) {
  const name = useId();
  const segments = filter.display === "segments";
  return (
    <fieldset className="m-0 flex flex-col gap-2 border-0 p-0">
      <legend className="mb-2 p-0 text-sm font-medium">{filter.label}</legend>
      <div className={cn("gap-2", segments ? "grid auto-cols-fr grid-flow-col" : "flex flex-wrap")}>
        {(filter.options ?? []).map((o) => (
          <label
            key={o.value}
            className={cn(
              "flex min-h-11 cursor-pointer items-center justify-center border border-(--color-border) bg-(--color-surface) px-4 text-sm text-(--color-fg) has-checked:border-(--color-primary) has-checked:bg-(--tint-primary) has-checked:font-semibold has-checked:text-(--on-tint-primary) has-focus-visible:outline-2 has-focus-visible:outline-(--color-primary)",
              segments ? "rounded-md" : "rounded-full",
            )}
          >
            <input type="radio" className="sr-only" name={name} value={o.value} checked={value === o.value} onChange={() => onChange(o.value)} />
            {o.label}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

/**
 * The filters of a list page (docs/design/10-ui-ux.md 4.2.2). On a wide
 * screen: the search box, then each filter, then "Clear filters" while any
 * is set. On a phone: the search box on its own row and a "Filters (n)"
 * button that opens a panel at the bottom of the screen; what is changed
 * there applies with "Show results" and is dropped when the panel is closed.
 * A page with no search box and at most two filters shows them side by side
 * on a phone as well, and a page with only a search box shows just that.
 *
 * `tags` are filters set some other way (a click on a name), shown with a
 * way to remove each; `tagCount` says how many there are. On a phone each
 * filter in force is shown the same way under the button.
 *
 * `pinned` names a filter that a phone shows on the page next to the button
 * (and in the panel too) instead of the search box; the search box then goes
 * into the panel (docs/plan/M3k-plan.md 2.1).
 */
export function FilterBar({
  search,
  filters,
  onClear,
  tags,
  tagCount = 0,
  pinned,
}: {
  search?: Search;
  filters: Filter[];
  onClear: () => void;
  tags?: ReactNode;
  tagCount?: number;
  pinned?: string;
}) {
  const t = useT();
  const wide = useWide();
  const [sheet, setSheet] = useState(false);
  const [staged, setStaged] = useState<Record<string, string>>({});
  const pin = filters.find((f) => f.key === pinned);
  // With a pinned filter the search box is in the panel, and counts as a filter there.
  const searching = Boolean(pin && search?.value.trim());
  const set = filters.filter(isActive).length + tagCount + (searching ? 1 : 0);
  const anything = set > 0 || Boolean(search?.value.trim());
  const clear = anything ? (
    <Button
      variant="ghost"
      className="text-(--color-primary)"
      onClick={onClear}
    >
      {t("filter.clear")}
    </Button>
  ) : null;

  if (wide || filters.length === 0 || (!search && filters.length <= 2)) {
    return (
      <div className="flex flex-col gap-2">
        <div
          className={cn(
            "flex flex-wrap items-start gap-2",
            !wide && "*:flex-1",
          )}
        >
          {search ? <SearchBox search={search} wide={wide} /> : null}
          {filters.map((f) => (
            <FilterSelect key={f.key} filter={f} />
          ))}
          {wide ? clear : null}
        </div>
        {tags ? (
          <div className="flex flex-wrap items-center gap-2">{tags}</div>
        ) : null}
        {!wide && clear ? <div>{clear}</div> : null}
      </div>
    );
  }

  // The key the search box is staged under: no filter has it.
  const SEARCH = " search";
  const open = () => {
    setStaged({ ...Object.fromEntries(filters.map((f) => [f.key, f.value])), ...(pin && search ? { [SEARCH]: search.value } : {}) });
    setSheet(true);
  };
  const apply = () => {
    for (const f of filters)
      if (staged[f.key] !== undefined && staged[f.key] !== f.value)
        f.onChange(staged[f.key]!);
    if (pin && search && staged[SEARCH] !== undefined && staged[SEARCH] !== search.value) search.onChange(staged[SEARCH]!);
    setSheet(false);
  };
  const optionLabel = (f: Filter) => (f.text ? f.value : (f.options ?? []).find((o) => o.value === f.value)?.label ?? f.value);
  const tag = (key: string, label: string, value: string, remove: () => void) => (
    <FilterTag key={key} label={t("filter.tag", { label, value })} removeLabel={t("filter.tag.remove", { label, value })} onRemove={remove} />
  );
  // Each filter in force, but the pinned one, which is in view already.
  const inForce = [
    ...filters.filter((f) => isActive(f) && f.key !== pinned).map((f) => tag(f.key, f.label, optionLabel(f), () => f.onChange(f.initial ?? ""))),
    ...(searching && search ? [tag(SEARCH, search.label, (search.tagValue ?? ((v: string) => v))(search.value.trim()), () => search.onChange(""))] : []),
  ];
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-start gap-2">
        {pin ? (
          <div className="flex min-w-0 flex-1 *:flex-1">
            <FilterSelect filter={pin} />
          </div>
        ) : search ? (
          <div className="min-w-0 flex-1">
            <SearchBox search={search} wide={false} />
          </div>
        ) : null}
        <Button
          className={cn(
            "shrink-0",
            set > 0 &&
              "border-(--color-primary) bg-(--tint-primary) font-semibold text-(--on-tint-primary)",
          )}
          aria-haspopup="dialog"
          onClick={open}
        >
          <Icon name="filter" size={16} />
          {set > 0 ? t("filter.open.count", { count: set }) : t("filter.open")}
        </Button>
      </div>
      {pin && search?.error ? (
        <p role="alert" className="m-0 text-xs text-(--color-danger)">
          {search.error}
        </p>
      ) : null}
      {tags || anything ? (
        <div className="flex flex-wrap items-center gap-2">
          {inForce}
          {tags}
          {clear}
        </div>
      ) : null}
      <Dialog
        open={sheet}
        side="bottom"
        title={t("filter.title")}
        onClose={() => setSheet(false)}
        footer={
          <>
            <Button
              onClick={() => {
                onClear();
                setSheet(false);
              }}
            >
              {t("filter.clear")}
            </Button>
            <Button variant="primary" onClick={apply}>
              {t("filter.apply")}
            </Button>
          </>
        }
      >
        {pin && search ? (
          <TextField
            label={search.label}
            value={staged[SEARCH] ?? search.value}
            placeholder={search.placeholder}
            maxLength={search.maxLength ?? 100}
            error={search.validate?.(staged[SEARCH] ?? search.value)}
            onChange={(e) => setStaged({ ...staged, [SEARCH]: e.target.value })}
          />
        ) : null}
        {filters.map((f) =>
          f.display && f.options ? (
            <ChoiceGroup key={f.key} filter={f} value={staged[f.key] ?? f.value} onChange={(v) => setStaged({ ...staged, [f.key]: v })} />
          ) : f.text ? (
            <TextField
              key={f.key}
              label={f.label}
              value={staged[f.key] ?? f.value}
              placeholder={f.text.placeholder}
              maxLength={f.text.maxLength}
              onChange={(e) =>
                setStaged({ ...staged, [f.key]: e.target.value })
              }
            />
          ) : (
            <SelectField
              key={f.key}
              label={f.label}
              value={staged[f.key] ?? f.value}
              onChange={(e) =>
                setStaged({ ...staged, [f.key]: e.target.value })
              }
            >
              <Options options={f.options ?? []} />
            </SelectField>
          ),
        )}
      </Dialog>
    </div>
  );
}

/** A filter set some other way than a drop-down, shown as a label with a button that removes it. */
export function FilterTag({
  label,
  removeLabel,
  onRemove,
}: {
  label: string;
  removeLabel: string;
  onRemove: () => void;
}) {
  return (
    <span className="inline-flex min-h-8 items-center gap-1 rounded-full border border-(--color-primary) bg-(--tint-primary) pl-3 text-sm text-(--on-tint-primary)">
      {label}
      <button
        type="button"
        aria-label={removeLabel}
        onClick={onRemove}
        className="flex min-h-8 min-w-8 cursor-pointer items-center justify-center rounded-full border-0 bg-transparent text-(--on-tint-primary)"
      >
        <Icon name="close" size={14} />
      </button>
    </span>
  );
}
