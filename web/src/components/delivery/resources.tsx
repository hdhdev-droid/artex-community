"use client";

import { useState } from "react";

import { useLocale, useTranslations } from "next-intl";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { copyText } from "@/lib/utils";

import {
  type Audit,
  type DeliveryRequest,
  type Document,
  documentKey,
  jsonRequest,
  type Member,
  type Template,
  useDeliveryResource,
} from "./data";
import { Field, Section, selectStyle, TextField } from "./fields";

function useRows<T>(request: DeliveryRequest, path: string) {
  const { data: rows, failed, reload } = useDeliveryResource<T[]>(request, path);
  return { rows, failed, reload };
}

export function Documents({ request }: { request: DeliveryRequest }) {
  const t = useTranslations("delivery");
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const [activeDocument, setActiveDocument] = useState<Document>();
  const [busy, setBusy] = useState(false);
  const list = useRows<Document>(request, "/documents?q=" + encodeURIComponent(search));

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Section title={t("documents")}>
        <form
          className="flex items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            setSearch(query);
            list.reload();
          }}
        >
          <TextField label={t("search")} value={query} change={setQuery} />
          <Button variant="outline" type="submit">
            {t("search")}
          </Button>
        </form>
        {list.failed && (
          <Button variant="outline" onClick={list.reload}>
            {t("retry")}
          </Button>
        )}
        {!list.rows && !list.failed && <p role="status">{t("loading")}</p>}
        {list.rows?.length === 0 && <p>{t("empty")}</p>}
        {list.rows?.map((row) => (
          <Button
            key={documentKey(row)}
            variant="outline"
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              try {
                const detail = await request<{ name: string; content: string }>(
                  "/documents/" + row.id + "?version=" + row.version,
                );
                setActiveDocument(row);
                setName(detail.name);
                setContent(detail.content);
              } catch {
                toast.error(t("failed"));
              } finally {
                setBusy(false);
              }
            }}
          >
            {row.name} · v{row.version}
          </Button>
        ))}
      </Section>
      <Section title={t(activeDocument ? "newVersion" : "newDocument")}>
        {activeDocument && (
          <Button
            variant="outline"
            disabled={busy}
            onClick={() => {
              setActiveDocument(undefined);
              setName("");
              setContent("");
            }}
          >
            {t("newDocument")}
          </Button>
        )}
        <form
          className="grid gap-3"
          onSubmit={async (event) => {
            event.preventDefault();
            setBusy(true);
            try {
              await request(
                "/documents" + (activeDocument ? "/" + activeDocument.id : ""),
                jsonRequest("POST", { name, content }),
              );
              setName("");
              setContent("");
              setActiveDocument(undefined);
              setSearch("");
              setQuery("");
              list.reload();
              toast.success(t("saved"));
            } catch {
              toast.error(t("failed"));
            } finally {
              setBusy(false);
            }
          }}
        >
          <Field label={t("uploadText")}>
            <Input
              type="file"
              accept=".txt,.md,.pdf,.docx"
              disabled={busy}
              onChange={async (event) => {
                const input = event.currentTarget;
                const file = input.files?.[0];
                if (!file) return;
                const format = file.name.split(".").pop()?.toLowerCase();
                setBusy(true);
                try {
                  let text: string;
                  if (format === "pdf" || format === "docx") {
                    if (file.size > 4 * 1024 * 1024) throw new Error("413");
                    const extracted = await request<{ content: string }>("/documents/extract?format=" + format, {
                      method: "POST",
                      body: file,
                    });
                    text = extracted.content;
                  } else {
                    if (file.size > 200_000 || (format !== "txt" && format !== "md")) throw new Error();
                    text = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer());
                    if (text.length > 50000 || text.includes("\0")) throw new Error();
                  }
                  setName(file.name.slice(0, 160));
                  setContent(text);
                } catch (error) {
                  const status = error instanceof Error ? error.message : "";
                  toast.error(t(status === "503" ? "pdfUnavailable" : status === "429" ? "pdfBusy" : "invalidFile"));
                } finally {
                  setBusy(false);
                  input.value = "";
                }
              }}
            />
          </Field>
          <TextField label={t("documentName")} value={name} change={setName} required />
          <TextField label={t("content")} value={content} change={setContent} max={50000} multiline required />
          <Button type="submit" disabled={busy}>
            {t("save")}
          </Button>
        </form>
      </Section>
    </div>
  );
}

export function Templates({ request }: { request: DeliveryRequest }) {
  const t = useTranslations("delivery");
  const [name, setName] = useState("");
  const [issuer, setIssuer] = useState("");
  const [author, setAuthor] = useState("");
  const [logo, setLogo] = useState<string>();
  const [hasLogo, setHasLogo] = useState(false);
  const [baseVersion, setBaseVersion] = useState(0);
  const [busy, setBusy] = useState(false);
  const list = useRows<Template>(request, "/templates");
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Section title={t("templates")}>
        {list.failed && (
          <Button variant="outline" onClick={list.reload}>
            {t("retry")}
          </Button>
        )}
        {!list.rows && !list.failed && <p role="status">{t("loading")}</p>}
        {list.rows?.length === 0 && <p>{t("empty")}</p>}
        {list.rows?.map((row) => (
          <Button
            key={row.name + "/" + row.version}
            variant="outline"
            onClick={() => {
              setName(row.name);
              setIssuer(row.issuer);
              setAuthor(row.author);
              setHasLogo(row.has_logo);
              setLogo(undefined);
              setBaseVersion(row.version);
            }}
          >
            {row.name} · v{row.version}
          </Button>
        ))}
      </Section>
      <Section title={t("newTemplate")}>
        <form
          className="grid gap-3"
          onSubmit={async (event) => {
            event.preventDefault();
            setBusy(true);
            try {
              await request(
                "/templates",
                jsonRequest("POST", { name, issuer, author, logo, base_version: baseVersion }),
              );
              list.reload();
              setName("");
              setIssuer("");
              setAuthor("");
              setHasLogo(false);
              setLogo(undefined);
              setBaseVersion(0);
              toast.success(t("saved"));
            } catch {
              toast.error(t(logo ? "logoInvalid" : "failed"));
            } finally {
              setBusy(false);
            }
          }}
        >
          <TextField
            label={t("template")}
            value={name}
            change={(value) => {
              setName(value);
              setBaseVersion(0);
              setHasLogo(false);
            }}
            max={100}
            required
          />
          <TextField label={t("issuer")} value={issuer} change={setIssuer} required />
          <TextField label={t("author")} value={author} change={setAuthor} max={100} />
          <Field label={t("logo")}>
            <Input
              type="file"
              accept="image/png,image/jpeg"
              onChange={async (event) => {
                const input = event.currentTarget;
                const file = input.files?.[0];
                if (!file) return;
                try {
                  if (file.size > 100_000 || !["image/png", "image/jpeg"].includes(file.type)) throw new Error();
                  const bytes = new Uint8Array(await file.arrayBuffer());
                  setLogo(btoa(Array.from(bytes, (byte) => String.fromCharCode(byte)).join("")));
                } catch {
                  toast.error(t("logoInvalid"));
                } finally {
                  input.value = "";
                }
              }}
            />
          </Field>
          {(logo || (hasLogo && logo === undefined)) && (
            <Button type="button" variant="outline" onClick={() => setLogo("")}>
              {t("clearLogo")}
            </Button>
          )}
          <Button type="submit" disabled={busy}>
            {t("save")}
          </Button>
        </form>
      </Section>
    </div>
  );
}

export function Access({ request }: { request: DeliveryRequest }) {
  const t = useTranslations("delivery");
  const locale = useLocale();
  const [name, setName] = useState("");
  const [role, setRole] = useState("customer");
  const [issuedKey, setIssuedKey] = useState<{ token: string; expires_at: string }>();
  const [lifetime, setLifetime] = useState("30");
  const [rotating, setRotating] = useState<Member>();
  const [busy, setBusy] = useState(false);
  const members = useRows<Member>(request, "/members");
  const audit = useRows<Audit>(request, "/audit");
  const days = Number(lifetime);
  const validLifetime = Number.isInteger(days) && days >= 1 && days <= 365;

  async function issue(path: string, member?: { name: string; role: string }) {
    if (!validLifetime) return;
    setBusy(true);
    try {
      const result = await request<{ token: string; expires_at: string }>(
        path,
        jsonRequest("POST", { ...member, ttl_days: days }),
      );
      setIssuedKey(result);
      if (member) setName("");
      setRotating(undefined);
      members.reload();
      audit.reload();
    } catch {
      toast.error(t("failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Section title={t("access")}>
        <Field label={t("keyLifetime")}>
          <Input
            type="number"
            value={lifetime}
            min={1}
            max={365}
            onChange={(event) => setLifetime(event.target.value)}
          />
        </Field>
        <form
          className="grid gap-3"
          onSubmit={async (event) => {
            event.preventDefault();
            await issue("/members", { name, role });
          }}
        >
          <TextField label={t("member")} value={name} change={setName} max={100} required />
          <Field label={t("role")}>
            <select className={selectStyle} value={role} onChange={(event) => setRole(event.target.value)}>
              <option value="customer">{t("customer")}</option>
              <option value="analyst">{t("analyst")}</option>
            </select>
          </Field>
          <Button type="submit" disabled={busy || !validLifetime}>
            {t("issue")}
          </Button>
        </form>
        {issuedKey && (
          <div className="grid gap-2 rounded-md border p-3">
            <p className="text-sm">{t("keyOnce")}</p>
            <code className="break-all text-sm">{issuedKey.token}</code>
            <p className="text-sm">{t("expiresAt", { date: new Date(issuedKey.expires_at).toLocaleString(locale) })}</p>
            <div className="flex gap-2">
              <Button
                variant="outline"
                onClick={async () => {
                  const copied = await copyText(issuedKey.token);
                  if (copied) toast.success(t("copied"));
                  else toast.error(t("failed"));
                }}
              >
                {t("copy")}
              </Button>
              <Button variant="outline" onClick={() => setIssuedKey(undefined)}>
                {t("close")}
              </Button>
            </div>
          </div>
        )}
        {members.failed && (
          <Button variant="outline" onClick={members.reload}>
            {t("retry")}
          </Button>
        )}
        {members.rows?.map((row) => (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-2 text-sm" key={row.id}>
            <div className="grid gap-1">
              <span>
                {row.name} · {t(row.role)}
              </span>
              <span className="text-xs text-muted-foreground">
                {row.revoked_at
                  ? t("revoked")
                  : row.expires_at
                    ? t(new Date(row.expires_at).getTime() <= Date.now() ? "expiredAt" : "expiresAt", {
                        date: new Date(row.expires_at).toLocaleString(locale),
                      })
                    : t("legacyKey")}
              </span>
            </div>
            {!row.revoked_at && (
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant="outline" disabled={busy} onClick={() => setRotating(row)}>
                  {t("rotateKey")}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy}
                  onClick={async () => {
                    setBusy(true);
                    try {
                      await request("/members/" + row.id, { method: "DELETE" });
                      setIssuedKey(undefined);
                      setRotating(undefined);
                      members.reload();
                      audit.reload();
                    } catch {
                      toast.error(t("failed"));
                    } finally {
                      setBusy(false);
                    }
                  }}
                >
                  {t("revoke")}
                </Button>
              </div>
            )}
            {rotating?.id === row.id && (
              <div className="grid w-full gap-2">
                <p>{t("rotateKeyHelp", { name: row.name })}</p>
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" disabled={busy || !validLifetime} onClick={() => void issue("/members/" + row.id)}>
                    {t("rotateKey")}
                  </Button>
                  <Button size="sm" variant="outline" disabled={busy} onClick={() => setRotating(undefined)}>
                    {t("cancelEdit")}
                  </Button>
                </div>
              </div>
            )}
          </div>
        ))}
      </Section>
      <Section title={t("audit")}>
        <Button variant="outline" onClick={audit.reload}>
          {t("refresh")}
        </Button>
        {audit.failed && <p role="alert">{t("failed")}</p>}
        {!audit.rows && !audit.failed && <p role="status">{t("loading")}</p>}
        {audit.rows?.length === 0 && <p>{t("empty")}</p>}
        <div className="grid max-h-[36rem] gap-2 overflow-auto">
          {audit.rows?.map((row) => (
            <div key={row.id} className="grid gap-1 border-b pb-2 text-sm">
              <span>
                {t("auditActions." + row.action.replace(".", "_"))} · {new Date(row.date).toLocaleString(locale)}
              </span>
              <span className="break-all text-xs text-muted-foreground">
                {row.actor} · {row.subject}
              </span>
            </div>
          ))}
        </div>
      </Section>
    </div>
  );
}
