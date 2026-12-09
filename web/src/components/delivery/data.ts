import { useCallback, useEffect, useRef, useState } from "react";

export type Role = "admin" | "analyst" | "customer";
export type ReportLanguage = "ko" | "en";
export type Identity = { name: string; role: Role; project: string; project_name: string };
export type Project = { id: string; name: string; company: string; task: string | null };
export type Source = { task_id: string; company_id: string; task: string; company: string };
export type ProjectList = { projects: Project[]; sources: Source[] };

export type Review = {
  title: string;
  impact: string;
  remediation: string;
  rationale: string;
  vector: string;
  score?: number;
  evidence_note: string;
};
export const emptyReview: Review = {
  title: "",
  impact: "",
  remediation: "",
  rationale: "",
  vector: "",
  evidence_note: "",
};
export type Evidence = { id: string; role: string; http_status?: number; caption?: string };
export type Defense = { id: string; source: string; detection: string; prevention: string; date: string };
export type Finding = { id: string; name: string; status: string; severity: string; reviewed: boolean };
export type FindingDetail = {
  review: Partial<Review>;
  evidence: Evidence[];
  suggested_title: string;
  suggested_remediation: string;
};
export type Selection = {
  id: string;
  evidence: string[];
  evidence_captions?: Record<string, string>;
  include_note: boolean;
};
export type Template = { name: string; issuer: string; author: string; version: number; has_logo: boolean };
export type Document = { id: string; name: string; version: number; date: string };
export type Member = { id: string; name: string; role: Role; revoked_at: string | null; expires_at: string | null };
export type Audit = { id: string; actor: string; action: string; subject: string; date: string };
export type Report = {
  id: string;
  title: string;
  created_at: string;
  created_by: string | null;
  published_at: string | null;
  published_by: string | null;
  stale: boolean;
  withdrawn_at: string | null;
  replaced_by: string | null;
};
export type ReportPage = {
  published_at: string | null;
  withdrawn_at: string | null;
  withdrawal_reason: string | null;
  revision: number | null;
  replaces_id: string | null;
  replaced_by: string | null;
  snapshot: {
    title: string;
    project: string;
    summary: string;
    issuer: string;
    author: string;
    language?: ReportLanguage;
    template: string;
    template_version: number;
    logo?: { png: string; width: number; height: number };
    findings: {
      id: string;
      severity: string;
      status: string;
      review: Review;
      evidence: Evidence[];
      defense: Defense[];
      include_note?: boolean;
    }[];
    citations: Pick<Document, "id" | "name" | "version">[];
  };
};

export type DraftSource = { id: string; report: ReportPage; action: "edit" | "replace" };

export type DeliveryRequest = <T>(path: string, init?: RequestInit, download?: boolean) => Promise<T>;

export function useDeliveryResource<T>(request: DeliveryRequest, path: string) {
  const [data, setData] = useState<T>();
  const [failed, setFailed] = useState(false);
  const [loading, setLoading] = useState(true);
  const pending = useRef<AbortController | null>(null);

  const reload = useCallback(() => {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    setLoading(true);
    setFailed(false);
    void request<T>(path, { signal: controller.signal })
      .then((value) => {
        if (!controller.signal.aborted) setData(value);
      })
      .catch(() => {
        if (!controller.signal.aborted) setFailed(true);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
  }, [request, path]);

  useEffect(() => {
    reload();
    return () => pending.current?.abort();
  }, [reload]);

  return { data, failed, loading, reload };
}

export async function deliveryRequest<T>(
  base: string,
  token: string,
  path: string,
  init?: RequestInit,
  download = false,
) {
  const headers = new Headers(init?.headers);
  headers.set("Authorization", "Bearer " + token);
  if (typeof init?.body === "string" && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(base + path, {
    ...init,
    credentials: "omit",
    cache: "no-store",
    headers,
  });
  if (!response.ok) throw new Error(String(response.status));
  return (download ? await response.blob() : await response.json()) as T;
}

export function jsonRequest(method: string, body: unknown): RequestInit {
  return { method, body: JSON.stringify(body) };
}

export function documentKey(document: Pick<Document, "id" | "version">) {
  return document.id + "/" + document.version;
}
