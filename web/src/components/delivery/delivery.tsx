"use client";

import { useCallback, useEffect, useState } from "react";

import Link from "next/link";

import { useTranslations } from "next-intl";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { auth } from "@/lib/auth";

import {
  type DeliveryRequest,
  type DraftSource,
  deliveryRequest,
  type Identity,
  jsonRequest,
  type ProjectList,
  type Role,
} from "./data";
import { Field, Section, selectStyle, TextField } from "./fields";
import { DraftForm, ReportHistory } from "./reports";
import { Access, Documents, Templates } from "./resources";

export function DeliveryAdmin() {
  const t = useTranslations("delivery");
  const [list, setList] = useState<ProjectList>();
  const [project, setProject] = useState("");
  const [source, setSource] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const call: DeliveryRequest = useCallback(
    <T,>(path: string, init?: RequestInit, download?: boolean) =>
      deliveryRequest<T>("/api/delivery", auth.getToken() ?? "", path, init, download),
    [],
  );
  const load = useCallback(async () => {
    setFailed(false);
    try {
      setList(await call<ProjectList>("/projects"));
    } catch {
      setFailed(true);
    }
  }, [call]);
  useEffect(() => {
    void load();
  }, [load]);
  const projectCall: DeliveryRequest = useCallback(
    <T,>(path: string, init?: RequestInit, download?: boolean) => call<T>("/" + project + path, init, download),
    [call, project],
  );

  return (
    <div className="mx-auto grid w-full max-w-6xl gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-semibold">{t("title")}</h1>
        <Link className="text-sm text-primary underline underline-offset-4" href="/report-access/">
          {t("portal")}
        </Link>
      </header>
      {failed && (
        <Button variant="outline" onClick={() => void load()}>
          {t("retry")}
        </Button>
      )}
      {!list && !failed && <p role="status">{t("loading")}</p>}
      {list && (
        <div className="grid gap-4 md:grid-cols-2">
          <Section title={t("project")}>
            <Field label={t("pickProject")}>
              <select className={selectStyle} value={project} onChange={(event) => setProject(event.target.value)}>
                <option value="">{t("pickProject")}</option>
                {list.projects.map((row) => (
                  <option key={row.id} value={row.id}>
                    {row.company} · {row.name}
                  </option>
                ))}
              </select>
            </Field>
          </Section>
          <Section title={t("newProject")}>
            {list.sources.length === 0 ? (
              <p className="text-sm text-muted-foreground">{t("noSources")}</p>
            ) : (
              <form
                className="grid gap-3"
                onSubmit={async (event) => {
                  event.preventDefault();
                  const selected = list.sources.find((row) => row.task_id === source);
                  if (!selected) return;
                  setBusy(true);
                  try {
                    const result = await call<{ id: string }>(
                      "/projects",
                      jsonRequest("POST", {
                        name,
                        task_id: selected.task_id,
                        company_id: selected.company_id,
                      }),
                    );
                    setName("");
                    setSource("");
                    setProject(result.id);
                    await load();
                  } catch {
                    toast.error(t("failed"));
                  } finally {
                    setBusy(false);
                  }
                }}
              >
                <Field label={t("source")}>
                  <select
                    required
                    className={selectStyle}
                    value={source}
                    onChange={(event) => setSource(event.target.value)}
                  >
                    <option value="">{t("source")}</option>
                    {list.sources.map((row) => (
                      <option key={row.task_id} value={row.task_id}>
                        {row.company} · {row.task}
                      </option>
                    ))}
                  </select>
                </Field>
                <TextField label={t("projectName")} value={name} change={setName} required />
                <Button type="submit" disabled={busy}>
                  {t("create")}
                </Button>
              </form>
            )}
          </Section>
        </div>
      )}
      {project && <DeliveryWorkspace key={project} request={projectCall} accessRole="admin" canReadTraffic />}
    </div>
  );
}

export function DeliveryPortal() {
  const t = useTranslations("delivery");
  const [key, setKey] = useState("");
  const [session, setSession] = useState<{ token: string; identity: Identity }>();
  const [busy, setBusy] = useState(false);
  const request: DeliveryRequest = useCallback(
    <T,>(path: string, init?: RequestInit, download?: boolean) =>
      deliveryRequest<T>("/api/report-access", session?.token ?? "", path, init, download),
    [session],
  );
  return (
    <main className="mx-auto grid w-full max-w-6xl gap-5 p-5 sm:p-8">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-semibold">{t("portal")}</h1>
        {session && (
          <Button variant="outline" onClick={() => setSession(undefined)}>
            {t("disconnect")}
          </Button>
        )}
      </header>
      {session ? (
        <>
          <p className="text-sm text-muted-foreground">
            {session.identity.project_name} · {session.identity.name} · {t(session.identity.role)}
          </p>
          <DeliveryWorkspace key={session.identity.project} request={request} accessRole={session.identity.role} />
        </>
      ) : (
        <Section title={t("access")}>
          <form
            className="grid max-w-sm gap-3"
            onSubmit={async (event) => {
              event.preventDefault();
              const token = key.trim();
              setBusy(true);
              try {
                const identity = await deliveryRequest<Identity>("/api/report-access", token, "/identity");
                setSession({ token, identity });
                setKey("");
              } catch {
                toast.error(t("invalidKey"));
              } finally {
                setBusy(false);
              }
            }}
          >
            <TextField label={t("key")} value={key} change={setKey} max={64} required secret />
            <Button type="submit" disabled={busy}>
              {t("connect")}
            </Button>
          </form>
        </Section>
      )}
    </main>
  );
}

type Tab = "reports" | "draft" | "documents" | "templates" | "access";

function DeliveryWorkspace({
  request,
  accessRole: role,
  canReadTraffic = false,
}: {
  request: DeliveryRequest;
  accessRole: Role;
  canReadTraffic?: boolean;
}) {
  const t = useTranslations("delivery");
  const [tab, setTab] = useState<Tab>("reports");
  const [report, setReport] = useState("");
  const [draftSource, setDraftSource] = useState<DraftSource>();
  const tabs: Tab[] = role === "customer" ? ["reports"] : ["reports", "draft", "documents", "templates"];
  if (role === "admin") tabs.push("access");
  return (
    <>
      <nav aria-label={t("title")} className="flex flex-wrap gap-2 border-b pb-3">
        {tabs.map((item) => (
          <Button
            key={item}
            variant={tab === item ? "default" : "outline"}
            aria-pressed={tab === item}
            onClick={() => setTab(item)}
          >
            {t(item)}
          </Button>
        ))}
      </nav>
      {tab === "reports" && (
        <ReportHistory
          request={request}
          role={role}
          selected={report}
          select={setReport}
          openDraft={(source) => {
            setDraftSource(source);
            setTab("draft");
          }}
        />
      )}
      {tab === "draft" && (
        <DraftForm
          key={draftSource?.id ?? "new"}
          request={request}
          canReadTraffic={canReadTraffic}
          source={draftSource}
          cancel={() => {
            setDraftSource(undefined);
            setTab("reports");
          }}
          created={(id) => {
            setDraftSource(undefined);
            setReport(id);
            setTab("reports");
          }}
        />
      )}
      {tab === "documents" && <Documents request={request} />}
      {tab === "templates" && <Templates request={request} />}
      {tab === "access" && <Access request={request} />}
    </>
  );
}
