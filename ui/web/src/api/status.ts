import { useQuery } from "@tanstack/react-query";

import { useSessionSource } from "../session";
import { api, type Schemas, unwrap } from "./client";

export type Status = Schemas["Status"];
export type SyncStatus = Schemas["SyncStatus"];

// statusPollMs is how often the page asks again: the API computes the
// status every 30 seconds.
export const statusPollMs = 30_000;

// nobodyToSend is what a 401 does on the status page: nothing. It is
// public, and only the admin detail needs a session.
const nobodyToSend = () => {};

// useStatus is the status, as anyone may read it.
export function useStatus() {
  return useQuery({
    queryKey: ["status"],
    queryFn: () => unwrap(api.GET("/status"), nobodyToSend),
    refetchInterval: statusPollMs,
  });
}

// useStatusViewer is who is reading the status, or undefined for
// nobody: the page does not send anyone to sign in.
export function useStatusViewer() {
  const source = useSessionSource();
  return useQuery({
    queryKey: ["status", "viewer"],
    queryFn: async () => (source.initial ?? (await source.load().catch(() => undefined))) ?? null,
    staleTime: Infinity,
    refetchInterval: false,
  });
}

// useSyncStatus is the admin detail, asked for only for an admin.
export function useSyncStatus(admin: boolean) {
  return useQuery({
    queryKey: ["status", "sync"],
    queryFn: () => unwrap(api.GET("/status/sync"), nobodyToSend),
    enabled: admin,
    refetchInterval: statusPollMs,
  });
}
