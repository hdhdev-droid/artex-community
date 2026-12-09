"use client";

import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";

import { type DeliveryRequest, jsonRequest } from "./data";
import { Field, Section, selectStyle, TextField } from "./fields";

type Asset = { id: string; label: string };

export function FindingAttribution({ id, request, saved }: {
  id: string; request: DeliveryRequest; saved: () => void;
}) {
  const t = useTranslations("delivery");
  const [assets, setAssets] = useState<Asset[]>();
  const [asset, setAsset] = useState("");
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    let active = true;
    request<Asset[]>("/attributions?q=" + encodeURIComponent(filter)).then((rows) => {
      if (active) { setAssets(rows); setFailed(false); }
    }).catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [request, filter, retry]);

  return <Section title={t("assignAsset") + " #" + id}>
    <p className="text-sm text-muted-foreground">{t("attributionHelp")}</p>
    <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => {
      event.preventDefault();
      setAsset("");
      setAssets(undefined);
      setFilter(query);
      setRetry((value) => value + 1);
    }}>
      <TextField label={t("assetSearch")} value={query} change={setQuery} />
      <Button type="submit" variant="outline">{t("search")}</Button>
    </form>
    {failed ? <Button variant="outline" onClick={() => setRetry((value) => value + 1)}>{t("retry")}</Button> :
      !assets ? <p role="status">{t("loading")}</p> :
      assets.length === 0 ? <p>{t("empty")}</p> :
      <form className="grid gap-3" onSubmit={async (event) => {
        event.preventDefault();
        if (!asset) return;
        setBusy(true);
        try {
          await request("/attributions/" + id, jsonRequest("PUT", { asset_id: asset }));
          toast.success(t("saved"));
          saved();
        } catch {
          toast.error(t("changed"));
        } finally {
          setBusy(false);
        }
      }}>
        <Field label={t("companyAsset")}><select className={selectStyle} required value={asset}
          onChange={(event) => setAsset(event.target.value)}>
          <option value="">{t("companyAsset")}</option>
          {assets.map((row) => <option key={row.id} value={row.id}>{row.label} · #{row.id}</option>)}
        </select></Field>
        <Button type="submit" disabled={busy || !asset}>{t("assignAsset")}</Button>
      </form>}
  </Section>;
}
