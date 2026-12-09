"use client";

import { useEffect, useState } from "react";

import Image from "next/image";

import { useLocale, useTranslations } from "next-intl";
import { toast } from "sonner";

import { TrafficEvidenceViewer } from "@/components/traffic-evidence-viewer";
import { Button } from "@/components/ui/button";

import { FindingAttribution } from "./attribution";
import {
  type DeliveryRequest,
  type Document,
  type DraftSource,
  documentKey,
  emptyReview,
  type Finding,
  type FindingDetail,
  jsonRequest,
  type Report,
  type ReportLanguage,
  type ReportPage,
  type Review,
  type Role,
  type Selection,
  type Template,
  useDeliveryResource,
} from "./data";
import { Field, Section, selectStyle, TextField } from "./fields";

const statuses = [
  "confirmed",
  "all",
  "pending",
  "in_progress",
  "resolved",
  "fixed",
  "false_positive",
  "ignored",
  "duplicate",
  "risk_accepted",
];

function templateKey(template: Pick<Template, "name" | "version">) {
  return JSON.stringify([template.name, template.version]);
}

export function DraftForm({
  request,
  created,
  canReadTraffic,
  source,
  cancel,
}: {
  request: DeliveryRequest;
  created: (id: string) => void;
  canReadTraffic: boolean;
  source?: DraftSource;
  cancel: () => void;
}) {
  const t = useTranslations("delivery");
  const locale = useLocale();
  const initial = source?.report.snapshot;
  const originalTemplate = initial?.template
    ? { name: initial.template, version: initial.template_version }
    : undefined;
  const [status, setStatus] = useState("confirmed");
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const [before, setBefore] = useState<string[]>([]);
  const [selected, setSelected] = useState<Selection[]>(
    () =>
      initial?.findings.map((finding) => ({
        id: finding.id,
        evidence: finding.evidence.map((entry) => entry.id),
        evidence_captions: Object.fromEntries(
          finding.evidence.flatMap((entry) => (entry.caption ? [[entry.id, entry.caption]] : [])),
        ),
        include_note: finding.include_note ?? Boolean(finding.review.evidence_note),
      })) ?? [],
  );
  const [focused, setFocused] = useState("");
  const [templates, setTemplates] = useState<Template[]>([]);
  const [documents, setDocuments] = useState<Document[]>([]);
  const [docQuery, setDocQuery] = useState("");
  const [docSearch, setDocSearch] = useState("");
  const [citations, setCitations] = useState<Pick<Document, "id" | "name" | "version">[]>(initial?.citations ?? []);
  const [template, setTemplate] = useState(originalTemplate ? templateKey(originalTemplate) : "none");
  const [title, setTitle] = useState(initial?.title ?? "");
  const [summary, setSummary] = useState(initial?.summary ?? "");
  const [language, setLanguage] = useState<ReportLanguage>(
    initial ? (initial.language ?? "ko") : locale === "ko" ? "ko" : "en",
  );
  const [busy, setBusy] = useState(false);
  const editing = source?.action === "edit";
  const replaces = source?.action === "replace" ? source.id : source?.report.replaces_id;
  const unattributed = status === "unattributed";
  const templateOptions =
    originalTemplate && !templates.some((item) => templateKey(item) === templateKey(originalTemplate))
      ? [...templates, originalTemplate]
      : templates;

  const cursor = before.at(-1);
  const params = new URLSearchParams({ status, q: search });
  if (cursor) params.set("before", cursor);
  const {
    data: findings = [],
    failed,
    loading,
    reload: refreshList,
  } = useDeliveryResource<Finding[]>(request, "/findings?" + params.toString());

  useEffect(() => {
    let active = true;
    request<Template[]>("/templates")
      .then((rows) => {
        if (active) setTemplates(rows);
      })
      .catch(() => {
        if (active) toast.error(t("failed"));
      });
    return () => {
      active = false;
    };
  }, [request, t]);

  useEffect(() => {
    let active = true;
    request<Document[]>("/documents?q=" + encodeURIComponent(docSearch))
      .then((rows) => {
        if (active) setDocuments(rows);
      })
      .catch(() => {
        if (active) toast.error(t("failed"));
      });
    return () => {
      active = false;
    };
  }, [request, docSearch, t]);

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <div className="grid content-start gap-4">
        <Section title={t("findings")}>
          <form
            className="grid gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end"
            onSubmit={(event) => {
              event.preventDefault();
              setBefore([]);
              setSearch(query);
              setFocused("");
              if (search === query && !cursor) refreshList();
            }}
          >
            <TextField label={t("search")} value={query} change={setQuery} />
            <Field label={t("status")}>
              <select
                value={status}
                className={selectStyle}
                onChange={(event) => {
                  setStatus(event.target.value);
                  setBefore([]);
                  setFocused("");
                }}
              >
                {statuses.map((value) => (
                  <option key={value} value={value}>
                    {t("codes." + value)}
                  </option>
                ))}
                {canReadTraffic && <option value="unattributed">{t("unattributed")}</option>}
              </select>
            </Field>
            <Button type="submit" variant="outline">
              {t("search")}
            </Button>
          </form>
          {loading ? (
            <p role="status">{t("loading")}</p>
          ) : failed ? (
            <Button variant="outline" onClick={refreshList}>
              {t("retry")}
            </Button>
          ) : (
            <div className="grid max-h-96 gap-1 overflow-auto">
              {findings.length === 0 && <p className="text-sm text-muted-foreground">{t("empty")}</p>}
              {findings.map((finding) => {
                const checked = selected.some((value) => value.id === finding.id);
                return (
                  <div
                    className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-md border p-2"
                    key={finding.id}
                  >
                    <label className="flex min-w-0 items-start gap-2 text-sm">
                      <input
                        type="checkbox"
                        checked={checked}
                        disabled={unattributed || (!checked && (!finding.reviewed || selected.length >= 50))}
                        onChange={() =>
                          setSelected((values) =>
                            checked
                              ? values.filter((value) => value.id !== finding.id)
                              : [...values, { id: finding.id, evidence: [], include_note: false }],
                          )
                        }
                      />
                      <span className="break-words">
                        {finding.name || "#" + finding.id}
                        <span className="block text-xs text-muted-foreground">
                          {finding.severity} · {t("codes." + finding.status)}
                        </span>
                      </span>
                    </label>
                    <Button variant="outline" size="sm" onClick={() => setFocused(finding.id)}>
                      {t(unattributed ? "assignAsset" : "review")}
                    </Button>
                  </div>
                );
              })}
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              disabled={!before.length || loading}
              onClick={() => {
                setBefore((value) => value.slice(0, -1));
              }}
            >
              {t("previous")}
            </Button>
            <Button
              variant="outline"
              disabled={findings.length !== 50 || loading}
              onClick={() => {
                const row = findings.at(-1);
                if (row) setBefore((value) => [...value, row.id]);
              }}
            >
              {t("next")}
            </Button>
          </div>
        </Section>
        {focused && unattributed && (
          <FindingAttribution
            key={focused}
            id={focused}
            request={request}
            saved={() => {
              setFocused("");
              refreshList();
            }}
          />
        )}
        {focused && !unattributed && (
          <FindingReview
            key={focused}
            id={focused}
            request={request}
            canReadTraffic={canReadTraffic}
            saved={refreshList}
            selection={selected.find((value) => value.id === focused)}
            update={(selection) =>
              setSelected((values) => values.map((value) => (value.id === selection.id ? selection : value)))
            }
          />
        )}
      </div>
      <Section title={t(editing ? "editDraft" : replaces ? "replaceReport" : "draft")}>
        {replaces && <p className="text-sm text-muted-foreground">{t("replacementHelp")}</p>}
        <form
          className="grid gap-3"
          onSubmit={async (event) => {
            event.preventDefault();
            const chosen = templateOptions.find((item) => templateKey(item) === template);
            setBusy(true);
            try {
              const result = await request<{ id: string }>(
                editing ? "/reports/" + source.id : "/reports",
                jsonRequest(editing ? "PUT" : "POST", {
                  title,
                  summary,
                  language,
                  template: chosen?.name ?? "",
                  template_version: chosen?.version ?? 0,
                  findings: selected,
                  citations: citations.map(({ id, version }) => ({ id, version })),
                  revision: editing ? source.report.revision : 0,
                  replaces_id: replaces ?? "",
                }),
              );
              created(result.id);
            } catch (error) {
              toast.error(t(error instanceof Error && error.message === "409" ? "changed" : "failed"));
            } finally {
              setBusy(false);
            }
          }}
        >
          <TextField label={t("reportName")} value={title} change={setTitle} required />
          <TextField label={t("summary")} value={summary} change={setSummary} max={6000} multiline required />
          <Field label={t("reportLanguage")}>
            <select
              className={selectStyle}
              value={language}
              onChange={(event) => setLanguage(event.target.value === "ko" ? "ko" : "en")}
            >
              <option value="ko" lang="ko">
                한국어
              </option>
              <option value="en" lang="en">
                English
              </option>
            </select>
          </Field>
          <Field label={t("template")}>
            <select className={selectStyle} value={template} onChange={(event) => setTemplate(event.target.value)}>
              <option value="none">{t("defaultTemplate")}</option>
              {templateOptions.map((row) => (
                <option key={templateKey(row)} value={templateKey(row)}>
                  {row.name} · v{row.version}
                </option>
              ))}
            </select>
          </Field>
          <fieldset className="grid max-h-52 gap-2 overflow-auto rounded-md border p-2">
            <legend className="text-sm font-medium">{t("citations")}</legend>
            <div className="flex flex-wrap items-end gap-2">
              <TextField label={t("search")} value={docQuery} change={setDocQuery} />
              <Button type="button" variant="outline" onClick={() => setDocSearch(docQuery)}>
                {t("search")}
              </Button>
            </div>
            {documents.map((row) => {
              const checked = citations.some((item) => documentKey(item) === documentKey(row));
              return (
                <label key={documentKey(row)} className="flex gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={citations.length >= 30 && !checked}
                    onChange={() =>
                      setCitations((items) =>
                        checked ? items.filter((item) => documentKey(item) !== documentKey(row)) : [...items, row],
                      )
                    }
                  />
                  {row.name} · v{row.version}
                </label>
              );
            })}
          </fieldset>
          {citations.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {citations.map((row) => (
                <Button
                  key={documentKey(row)}
                  type="button"
                  variant="outline"
                  size="sm"
                  aria-label={t("remove") + " " + row.name}
                  onClick={() =>
                    setCitations((items) => items.filter((item) => documentKey(item) !== documentKey(row)))
                  }
                >
                  {row.name} · v{row.version} ×
                </Button>
              ))}
            </div>
          )}
          <p className="text-sm text-muted-foreground">{t("selected", { count: selected.length })}</p>
          {selected.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {selected.map((value) => (
                <div key={value.id} className="flex gap-1">
                  <Button type="button" variant="outline" size="sm" onClick={() => setFocused(value.id)}>
                    #{value.id}
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    aria-label={t("remove") + " #" + value.id}
                    onClick={() => setSelected((values) => values.filter((item) => item.id !== value.id))}
                  >
                    {t("remove")}
                  </Button>
                </div>
              ))}
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || selected.length === 0}>
              {t(editing ? "saveDraft" : "createDraft")}
            </Button>
            {source && (
              <Button type="button" variant="outline" disabled={busy} onClick={cancel}>
                {t("cancelEdit")}
              </Button>
            )}
          </div>
        </form>
      </Section>
    </div>
  );
}

function FindingReview({
  id,
  request,
  saved,
  selection,
  update,
  canReadTraffic,
}: {
  id: string;
  request: DeliveryRequest;
  saved: () => void;
  selection?: Selection;
  update: (value: Selection) => void;
  canReadTraffic: boolean;
}) {
  const t = useTranslations("delivery");
  const [review, setReview] = useState<Review>(emptyReview);
  const [busy, setBusy] = useState(false);
  const [binding, setBinding] = useState<string | null>(null);
  const { data: detail, failed, reload } = useDeliveryResource<FindingDetail>(request, "/findings/" + id);

  useEffect(() => {
    if (detail) setReview({ ...emptyReview, ...detail.review });
  }, [detail]);

  const fields = ["title", "impact", "remediation", "rationale", "vector", "evidence_note"] as const;
  const unavailableEvidence =
    detail && selection
      ? selection.evidence.filter((selectedId) => !detail.evidence.some((row) => row.id === selectedId))
      : [];

  function setEvidence(evidenceId: string, include: boolean) {
    if (!selection) return;
    const captions = { ...selection.evidence_captions };
    if (!include) delete captions[evidenceId];
    update({
      ...selection,
      evidence_captions: captions,
      evidence: include
        ? [...selection.evidence, evidenceId]
        : selection.evidence.filter((value) => value !== evidenceId),
    });
  }

  return (
    <Section title={t("review") + " #" + id}>
      {!detail ? (
        failed ? (
          <Button variant="outline" onClick={reload}>
            {t("retry")}
          </Button>
        ) : (
          <p role="status">{t("loading")}</p>
        )
      ) : (
        <form
          className="grid gap-3"
          onSubmit={async (event) => {
            event.preventDefault();
            setBusy(true);
            try {
              await request("/findings/" + id, jsonRequest("PUT", review));
              reload();
              saved();
              toast.success(t("saved"));
            } catch (error) {
              toast.error(t(error instanceof Error && error.message === "400" ? "reviewInvalid" : "failed"));
            } finally {
              setBusy(false);
            }
          }}
        >
          {((!review.title && detail.suggested_title) || (!review.remediation && detail.suggested_remediation)) && (
            <Button
              type="button"
              variant="outline"
              onClick={() =>
                setReview((current) => ({
                  ...current,
                  title: current.title || detail.suggested_title,
                  remediation: current.remediation || detail.suggested_remediation,
                }))
              }
            >
              {t("useReviewSuggestions")}
            </Button>
          )}
          {fields.map((field) => (
            <TextField
              key={field}
              label={t("reviewFields." + field)}
              value={review[field]}
              change={(value) => setReview((current) => ({ ...current, [field]: value }))}
              multiline={field !== "title" && field !== "vector"}
              required={field !== "vector" && field !== "evidence_note"}
              max={field === "title" || field === "vector" ? 160 : field === "evidence_note" ? 1600 : 2000}
            />
          ))}
          {review.score !== undefined && <p className="text-sm">CVSS · {review.score.toFixed(1)}</p>}
          <Button type="submit" disabled={busy}>
            {t("saveReview")}
          </Button>
        </form>
      )}
      {detail && (selection !== undefined || detail.evidence.length > 0) && (
        <fieldset className="grid gap-2 rounded-md border p-2">
          <legend className="text-sm font-medium">{t(selection ? "publishedEvidence" : "evidence")}</legend>
          {selection && (
            <>
              <p className="text-xs text-muted-foreground">{t("evidenceHelp")}</p>
              <label className="flex gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={selection.include_note}
                  onChange={(event) => update({ ...selection, include_note: event.target.checked })}
                />
                {t("includeNote")}
              </label>
            </>
          )}
          {unavailableEvidence.map((evidenceId) => (
            <div key={evidenceId} className="flex flex-wrap items-center justify-between gap-2 text-sm">
              <span>
                {t("evidence")} #{evidenceId} · {t("changed")}
              </span>
              <Button type="button" variant="outline" size="sm" onClick={() => setEvidence(evidenceId, false)}>
                {t("remove")}
              </Button>
            </div>
          ))}
          {detail.evidence.map((row) => {
            const checked = selection?.evidence.includes(row.id) ?? false;
            const label =
              "#" + row.id + " · " + t("codes." + row.role) + (row.http_status ? " · HTTP " + row.http_status : "");
            return (
              <div key={row.id} className="grid gap-2 text-sm">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  {selection ? (
                    <label className="flex gap-2">
                      <input
                        type="checkbox"
                        checked={checked}
                        disabled={!checked && selection.evidence.length >= 20}
                        onChange={(event) => setEvidence(row.id, event.target.checked)}
                      />
                      {label}
                    </label>
                  ) : (
                    <span>{label}</span>
                  )}
                  {canReadTraffic && (
                    <Button type="button" variant="outline" size="sm" onClick={() => setBinding(row.id)}>
                      {t("viewEvidence", { id: row.id })}
                    </Button>
                  )}
                </div>
                {checked && selection && (
                  <TextField
                    label={t("evidenceCaption", { id: row.id })}
                    value={selection.evidence_captions?.[row.id] ?? ""}
                    max={500}
                    change={(caption) =>
                      update({ ...selection, evidence_captions: { ...selection.evidence_captions, [row.id]: caption } })
                    }
                  />
                )}
              </div>
            );
          })}
        </fieldset>
      )}
      {canReadTraffic && binding !== null && (
        <TrafficEvidenceViewer findingId={id} bindingId={binding} onClose={() => setBinding(null)} />
      )}
    </Section>
  );
}

export function ReportHistory({
  request,
  role,
  selected,
  select,
  openDraft,
}: {
  request: DeliveryRequest;
  role: Role;
  selected: string;
  select: (value: string) => void;
  openDraft: (source: DraftSource) => void;
}) {
  const t = useTranslations("delivery");
  const locale = useLocale();
  const [version, setVersion] = useState(0);
  const [page, setPage] = useState(1);
  const { data: rows, failed, loading, reload } = useDeliveryResource<Report[]>(request, "/reports?page=" + page);

  return (
    <div className="grid gap-4 lg:grid-cols-[minmax(16rem,1fr)_2fr]">
      <Section title={t("reports")}>
        {failed ? (
          <Button variant="outline" onClick={reload}>
            {t("retry")}
          </Button>
        ) : loading || !rows ? (
          <p role="status">{t("loading")}</p>
        ) : rows.length === 0 ? (
          <p>{t("empty")}</p>
        ) : (
          rows.map((row) => (
            <Button
              key={row.id}
              variant={selected === row.id ? "secondary" : "outline"}
              className="h-auto min-h-12 flex-col items-start whitespace-normal text-left"
              onClick={() => select(row.id)}
            >
              <span>{row.title}</span>
              <span className="text-xs text-muted-foreground">
                {t(
                  row.replaced_by
                    ? "superseded"
                    : row.withdrawn_at
                      ? "withdrawn"
                      : row.published_at
                        ? "published"
                        : "draft",
                )}
                {" · " + new Date(row.withdrawn_at ?? row.published_at ?? row.created_at).toLocaleDateString(locale)}
                {row.stale && " · " + t("changed")}
              </span>
              {(row.published_by ?? row.created_by) && (
                <span className="break-all text-xs">{row.published_by ?? row.created_by}</span>
              )}
            </Button>
          ))
        )}
        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            disabled={loading || !rows || page <= 1}
            onClick={() => setPage((value) => value - 1)}
          >
            {t("previous")}
          </Button>
          <Button
            variant="outline"
            disabled={loading || rows?.length !== 50}
            onClick={() => setPage((value) => value + 1)}
          >
            {t("next")}
          </Button>
        </div>
      </Section>
      {selected && (
        <ReportPreview
          key={selected + "/" + version}
          request={request}
          role={role}
          id={selected}
          stale={rows?.find((row) => row.id === selected)?.stale}
          reload={() => {
            reload();
            setVersion((value) => value + 1);
          }}
          select={select}
          openDraft={openDraft}
        />
      )}
    </div>
  );
}

function ReportPreview({
  request,
  role,
  id,
  stale,
  reload,
  select,
  openDraft,
}: {
  request: DeliveryRequest;
  role: Role;
  id: string;
  stale?: boolean;
  reload: () => void;
  select: (id: string) => void;
  openDraft: (source: DraftSource) => void;
}) {
  const t = useTranslations("delivery");
  const [busy, setBusy] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const [withdrawing, setWithdrawing] = useState(false);
  const [reason, setReason] = useState("");
  const { data, failed, reload: reloadPreview } = useDeliveryResource<ReportPage>(request, "/reports/" + id);
  if (failed)
    return (
      <Button variant="outline" onClick={reloadPreview}>
        {t("retry")}
      </Button>
    );
  if (!data) return <p role="status">{t("loading")}</p>;
  const { snapshot } = data;
  const report = data;
  async function download(preview: boolean) {
    setBusy(true);
    try {
      const path = preview ? "/preview/" + id + "?revision=" + report.revision : "/download/" + id;
      const blob = await request<Blob>(path, undefined, true);
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = (preview ? "artex-draft-" : "artex-report-") + id + ".docx";
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch {
      toast.error(t("failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Section title={snapshot.title}>
      {stale && (
        <p role="status" className="text-sm text-muted-foreground">
          {t(data.published_at ? "changed" : "refreshDraftHelp")}
        </p>
      )}
      {data.withdrawn_at && (
        <p className="text-sm">
          {t(data.replaced_by ? "superseded" : "withdrawn")}
          {data.withdrawal_reason ? " · " + data.withdrawal_reason : ""}
        </p>
      )}
      {data.replaced_by && (
        <Button type="button" variant="outline" onClick={() => select(data.replaced_by ?? "")}>
          {t("openReplacement")}
        </Button>
      )}
      {snapshot.logo && (
        <Image
          unoptimized
          src={"data:image/png;base64," + snapshot.logo.png}
          width={snapshot.logo.width}
          height={snapshot.logo.height}
          alt={t("logo")}
          className="h-auto max-h-24 w-auto max-w-52 object-contain object-left"
        />
      )}
      <p className="text-sm text-muted-foreground">
        {[snapshot.project, snapshot.issuer, snapshot.author].filter(Boolean).join(" · ")}
      </p>
      <p className="whitespace-pre-wrap break-words text-sm">{snapshot.summary}</p>
      {snapshot.findings.map((finding) => (
        <article key={finding.id} className="grid gap-2 rounded-md border p-3 text-sm">
          <h3 className="font-semibold">{finding.review.title}</h3>
          <p>
            {finding.severity} · {t("codes." + finding.status)}
            {finding.review.score !== undefined && " · CVSS " + finding.review.score.toFixed(1)}
          </p>
          {(["impact", "remediation", "rationale", "evidence_note"] as const).map(
            (field) =>
              finding.review[field] && (
                <p key={field} className="whitespace-pre-wrap break-words">
                  <strong>{t("reviewFields." + field)}</strong> · {finding.review[field]}
                </p>
              ),
          )}
          {finding.evidence.map((row) => (
            <p key={row.id}>
              {t("evidence")} #{row.id} · {t("codes." + row.role)}
              {row.http_status ? " · HTTP " + row.http_status : ""}
              {row.caption && <span className="block break-words">{row.caption}</span>}
            </p>
          ))}
          {finding.defense.map((row) => (
            <p key={row.source + "/" + row.id}>
              {t("defense")} · {t("codes." + row.source)} · {t("codes." + row.detection)} /{" "}
              {t("codes." + row.prevention)} · {row.date}
            </p>
          ))}
        </article>
      ))}
      {snapshot.citations.length > 0 && (
        <div className="grid gap-1 text-sm">
          <strong>{t("citations")}</strong>
          {snapshot.citations.map((row) => (
            <p key={documentKey(row)}>
              {row.name} · v{row.version}
            </p>
          ))}
        </div>
      )}
      {data.published_at ? (
        <>
          <div className="flex flex-wrap gap-2">
            <Button disabled={busy} onClick={() => void download(false)}>
              {t("download")}
            </Button>
            {role !== "customer" && !data.replaced_by && (
              <Button variant="outline" disabled={busy} onClick={() => openDraft({ id, report, action: "replace" })}>
                {t("replaceReport")}
              </Button>
            )}
            {role === "admin" && !data.withdrawn_at && !withdrawing && (
              <Button variant="outline" disabled={busy} onClick={() => setWithdrawing(true)}>
                {t("withdrawReport")}
              </Button>
            )}
          </div>
          {withdrawing && (
            <form
              className="grid gap-2"
              onSubmit={async (event) => {
                event.preventDefault();
                if (!reason.trim()) return;
                setBusy(true);
                try {
                  await request("/withdraw/" + id, jsonRequest("POST", { reason }));
                  toast.success(t("withdrawn"));
                  reload();
                } catch (error) {
                  toast.error(t(error instanceof Error && error.message === "409" ? "changed" : "failed"));
                } finally {
                  setBusy(false);
                }
              }}
            >
              <TextField label={t("withdrawalReason")} value={reason} change={setReason} max={500} required multiline />
              <div className="flex gap-2">
                <Button type="submit" variant="destructive" disabled={busy || !reason.trim()}>
                  {t("withdrawReport")}
                </Button>
                <Button type="button" variant="outline" disabled={busy} onClick={() => setWithdrawing(false)}>
                  {t("cancelEdit")}
                </Button>
              </div>
            </form>
          )}
        </>
      ) : (
        role !== "customer" && (
          <div className="grid gap-2">
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={busy}
                onClick={() => openDraft({ id, report, action: "edit" })}
              >
                {t("editDraft")}
              </Button>
              <Button type="button" variant="outline" disabled={busy} onClick={() => void download(true)}>
                {t("previewDocx")}
              </Button>
            </div>
            {role === "admin" && (
              <>
                {data.replaces_id && <p className="text-sm text-muted-foreground">{t("replacementHelp")}</p>}
                <label className="flex gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={confirmed}
                    disabled={stale}
                    onChange={(event) => setConfirmed(event.target.checked)}
                  />
                  {t("confirmPreview")}
                </label>
                <Button
                  disabled={busy || !confirmed || stale}
                  onClick={async () => {
                    setBusy(true);
                    try {
                      await request(
                        "/reports/" + id,
                        jsonRequest("POST", { reviewed: confirmed, revision: data.revision }),
                      );
                      reload();
                    } catch (error) {
                      if (error instanceof Error && error.message === "409") {
                        toast.error(t("refreshDraftHelp"));
                        reload();
                      } else toast.error(t("failed"));
                    } finally {
                      setBusy(false);
                    }
                  }}
                >
                  {t("publish")}
                </Button>
              </>
            )}
          </div>
        )
      )}
    </Section>
  );
}
