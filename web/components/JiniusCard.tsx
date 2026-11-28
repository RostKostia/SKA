import { ChevronDown } from "lucide-react";
import { connectJinius, disconnectJinius } from "@/app/(app)/actions";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/Card";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { getApi } from "@/lib/api";
import { ApiError } from "@/lib/api/client";
import { formatDate } from "@/lib/format";

const ENVIRONMENTS = { integration: "Integration (test)", production: "Production" } as const;

// The profile's Jinius connection. Jinius has no user login, so "connecting" is a client id and secret
// that the server checks with a token request. The secret is stored encrypted and is never shown again:
// only a mask comes back.
export async function JiniusCard({ returnTo, className, style }: { returnTo: string; className?: string; style?: React.CSSProperties }) {
  let status;
  try {
    status = await getApi().getJinius();
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    return (
      <Card className={className} style={style}>
        <CardHeader>
          <CardTitle>Jinius</CardTitle>
        </CardHeader>
        <p className="text-sm text-muted">{error.message}</p>
      </Card>
    );
  }

  const needsAttention = status.connected && status.status === "failed";

  return (
    <Card aria-labelledby="jinius-title" className={className} style={style}>
      <CardHeader>
        <CardTitle id="jinius-title">Jinius</CardTitle>
        {status.connected ? (
          <Badge tone={needsAttention ? "danger" : "success"}>{needsAttention ? "Needs attention" : "Connected"}</Badge>
        ) : (
          <Badge>Not connected</Badge>
        )}
      </CardHeader>
      <CardContent>
        <p className="text-sm text-muted">
          {status.connected
            ? `Connected as ${status.client_id} (${status.environment ? ENVIRONMENTS[status.environment] : ""}).`
            : "Sign in to Jinius to send invoices and follow their payments."}
        </p>

        <details className="group grid gap-4">
          <Button asChild>
            <summary className="w-fit cursor-pointer list-none [&::-webkit-details-marker]:hidden">
              {status.connected ? "Manage Jinius" : "Sign in to Jinius"}
              <ChevronDown aria-hidden="true" className="size-4 text-muted transition-transform group-open:rotate-180" />
            </summary>
          </Button>

          <div className="grid gap-4">
            <p className="text-sm text-muted">
              Jinius has no sign-in of its own. Use the client id and client secret of your Jinius application; Kerdos checks them with Jinius before saving them.
            </p>

            {status.connected ? (
              <dl className="grid gap-3 text-sm sm:grid-cols-2">
                <div className="grid gap-1">
                  <dt className="text-muted">Environment</dt>
                  <dd>{status.environment ? ENVIRONMENTS[status.environment] : ""}</dd>
                </div>
                <div className="grid gap-1">
                  <dt className="text-muted">Client id</dt>
                  <dd className="break-all">{status.client_id}</dd>
                </div>
                <div className="grid gap-1">
                  <dt className="text-muted">Client secret</dt>
                  <dd aria-label="Client secret, hidden">{status.secret_mask}</dd>
                </div>
                {status.legal_entity ? (
                  <div className="grid gap-1">
                    <dt className="text-muted">Legal entity</dt>
                    <dd>{status.legal_entity}</dd>
                  </div>
                ) : null}
                <div className="grid gap-1">
                  <dt className="text-muted">Connected</dt>
                  <dd>{status.connected_at ? formatDate(status.connected_at.slice(0, 10)) : ""}</dd>
                </div>
                {status.last_checked_at ? (
                  <div className="grid gap-1">
                    <dt className="text-muted">Last checked</dt>
                    <dd>{formatDate(status.last_checked_at.slice(0, 10))}</dd>
                  </div>
                ) : null}
              </dl>
            ) : null}

            {status.last_error ? (
              <p role="alert" className="rounded-md border border-danger/40 bg-danger/10 px-3 py-2 text-sm text-danger">
                Jinius said: {status.last_error}. Connect again with working credentials.
              </p>
            ) : null}

            {!status.ready ? (
              <p role="status" className="rounded-md border border-warning/40 bg-warning/10 px-3 py-2 text-sm text-warning">
                This server has no KERDOS_TOKEN_KEY, so it cannot store a Jinius secret safely and connecting is off.
              </p>
            ) : null}

            <form action={connectJinius} className="grid gap-3 sm:grid-cols-2" autoComplete="off">
              <input type="hidden" name="returnTo" value={returnTo} />
              <label className="grid gap-1 text-sm font-medium sm:col-span-2">
                Environment
                <Select name="environment" defaultValue={status.environment ?? "integration"}>
                  <option value="integration">{ENVIRONMENTS.integration}</option>
                  <option value="production" disabled={!status.production}>
                    {ENVIRONMENTS.production}
                    {status.production ? "" : " (not set up on this server)"}
                  </option>
                </Select>
              </label>
              <label className="grid gap-1 text-sm font-medium">
                Client id
                <Input name="client_id" required autoComplete="off" defaultValue={status.client_id ?? ""} />
              </label>
              <label className="grid gap-1 text-sm font-medium">
                Client secret
                <Input name="client_secret" type="password" required autoComplete="new-password" placeholder={status.connected ? "Enter it again to replace it" : ""} />
              </label>
              <div className="sm:col-span-2">
                <Button type="submit" variant="primary" disabled={!status.ready}>
                  {status.connected ? "Replace and check" : "Connect and check"}
                </Button>
              </div>
            </form>

            {status.connected ? (
              <form action={disconnectJinius}>
                <input type="hidden" name="returnTo" value={returnTo} />
                <Button type="submit" variant="danger">Disconnect</Button>
              </form>
            ) : null}
          </div>
        </details>
      </CardContent>
    </Card>
  );
}
