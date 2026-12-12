import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { Button } from "@donaldgifford/design-system/components/button";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { IconMapOff } from "@tabler/icons-react";
import { type ErrorComponentProps, Link, useRouter } from "@tanstack/react-router";

// RouteError is every route's error boundary. Retry re-runs the route.
export function RouteError({ error, reset }: ErrorComponentProps) {
  const router = useRouter();
  const retry = () => {
    reset();
    void router.invalidate();
  };
  return <RouteErrorLayout title="Something went wrong" message={error instanceof Error ? error.message : String(error)} onRetry={retry} />;
}

// NotFound is an unknown route.
export function NotFound() {
  return (
    <EmptyState
      icon={IconMapOff}
      title="Not found"
      description="There is nothing here."
      action={
        <Button variant="outline" size="sm" nativeButton={false} render={<Link to="/" search={{ view: "needs-review" }} />}>
          Back to the inbox
        </Button>
      }
    />
  );
}
