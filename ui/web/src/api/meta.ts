import { useQuery } from "@tanstack/react-query";

import { api, unwrap } from "./client";

// useMeta is what the API says of itself. It changes only with a deploy.
export function useMeta() {
  return useQuery({
    queryKey: ["meta"],
    queryFn: () => unwrap(api.GET("/meta")),
    staleTime: Infinity,
    refetchInterval: false,
  });
}

// useSearchOn is whether lore has search: false until the API has said
// so, and when it could not say.
export function useSearchOn(): boolean {
  return useMeta().data?.search === true;
}
