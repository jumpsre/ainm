import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { Icon } from "../../layout/icons";

/**
 * The title of a page and its main actions (docs/design/10-ui-ux.md 4.2.0).
 * The title row is as high as a button, with or without one, so titles sit
 * at the same place on every page. A description and a line such as "as of"
 * go under it. On a phone, `back` puts a link to the parent list beside the
 * title; on wider screens the breadcrumb does that.
 */
export function PageHeader({
  title,
  actions,
  children,
  description,
  meta,
  back,
}: {
  title: string;
  actions?: ReactNode;
  /** Shown right after the title, such as a status badge. */
  children?: ReactNode;
  description?: ReactNode;
  meta?: ReactNode;
  back?: { to: string; label: string };
}) {
  return (
    <div className="flex flex-col gap-1">
      <div className="flex min-h-11 flex-wrap items-center gap-3">
        {back ? (
          <Link
            to={back.to}
            aria-label={back.label}
            className="-ml-2 inline-flex min-h-11 min-w-11 items-center justify-center rounded-md text-(--color-fg) md:hidden"
          >
            <Icon name="back" />
          </Link>
        ) : null}
        <h1 className="m-0 text-lg font-bold">{title}</h1>
        {children}
        <div className="flex-1" />
        {actions}
      </div>
      {description ? <div className="m-0 text-sm text-(--color-fg-muted)">{description}</div> : null}
      {meta ? <p className="m-0 text-xs text-(--color-fg-muted)">{meta}</p> : null}
    </div>
  );
}
