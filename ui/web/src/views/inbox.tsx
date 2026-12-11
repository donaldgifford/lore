import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { IconInbox } from "@tabler/icons-react";

// InboxView is the landing page. It is a placeholder until the API
// exists.
export function InboxView() {
  return <EmptyState icon={IconInbox} title="Nothing here yet" description="The inbox arrives with the API." />;
}
