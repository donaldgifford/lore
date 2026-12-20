# lore.hcl — a complete example. `lore config validate examples/lore.hcl`
# checks it without reading any of the files it names.

# One block per GitHub App. Most deployments have one.
app "home" {
  app_id    = 123456
  client_id = "Iv23liExampleClientId"

  # Paths to mounted secret files. The private key is read by the ingest
  # and worker roles, the client secret by the api role, and the webhook
  # secret by the ingest role.
  private_key_file    = "/etc/lore/secrets/app/private-key.pem"
  client_secret_file  = "/etc/lore/secrets/app/client-secret"
  webhook_secret_file = "/etc/lore/secrets/app/webhook-secret"

  # endpoint = "https://github.example.com/api/v3"   # GitHub Enterprise Server
}

# One block per account the App is installed on. An installation with no
# scope block is not ingested.
scope "donaldgifford" {
  app      = "home"
  include  = ["*"]
  exclude  = ["*-test-repo*", "scratch*"]
  archived = false
  forks    = false
}

scope "some-other-org" {
  app     = "home"
  include = ["platform", "infra-live", "docs"]
}

sync {
  backfill_since = "2024-01-01" # ignore threads closed before this
  comment_bodies = true         # false stores metadata only
  debounce       = "5s"         # how long a burst of events settles
  repair_every   = "15m"        # the repair schedule per installation
  grace_period   = "720h"       # how long an out-of-scope repository is kept
}

visibility {
  max_age = "10m" # how long a person's repository set is trusted
}

# Where each database role's DSN is mounted. A role reads only its own.
store {
  migrator_dsn_file = "/etc/lore/secrets/store/migrator-dsn"
  writer_dsn_file   = "/etc/lore/secrets/store/writer-dsn"
  api_dsn_file      = "/etc/lore/secrets/store/api-dsn"
}

# How long the store keeps what it can do without. Both are optional, and
# leaving one out keeps that data for good.
retention {
  deliveries     = "720h"  # webhook deliveries, with the bodies GitHub sent
  event_payloads = "2160h" # payloads of events that a later one replaced
}

admins {
  logins = ["donaldgifford"]
}

# Who may sign in. Admins always may; anyone else needs to be listed here
# or to be a member of a listed organisation. Someone who is neither is
# refused before lore stores anything of theirs.
signin {
  # app       = "home" # which App people authorise; needed with several
  logins      = ["a-collaborator"]
  orgs        = ["some-other-org"]
  session_ttl = "168h" # how long a sign-in lasts
}

# How people's GitHub tokens are sealed before they are stored. The api
# role needs this block; the others do not read it.
tokens {
  transit {
    address    = "https://openbao.example.com:8200"
    mount      = "transit"
    key        = "lore-tokens"
    token_file = "/var/run/secrets/openbao/token" # read on every call
    # ca_file  = "/etc/lore/openbao-ca.pem"

    # Instead of token_file: log in as the pod's ServiceAccount through
    # OpenBao's Kubernetes auth method (RUNBOOK-0001 has the policy).
    # kubernetes {
    #   mount    = "kubernetes"
    #   role     = "lore-api"
    #   jwt_file = "/var/run/secrets/openbao/serviceaccount/token"
    # }
  }

  # Local development only, instead of transit: a 32-byte key in a file.
  # key_file = "dev/secrets/tokens/key"
}

# What lore does on GitHub for the person asking: reviews and comments,
# each made with that person's own token. Optional.
actions {
  enabled       = true               # false makes lore read only
  review_footer = "Reviewed in lore" # the last line of a review; "" adds none
  # It may name the pull request with {owner}, {repo} and {number}, e.g.
  # a link to its page in lore:
  # review_footer = "<sub>Reviewed in [lore](https://lore.example.com/t/{owner}/{repo}/{number})</sub>"
}

# Where the search index lives: Meilisearch. Optional; without it lore runs
# without search. The index is derived from the store and can be rebuilt
# at any time. The api role reads only search_key_file and the worker only
# index_key_file, so the api role can hold a key that cannot write.
search {
  url             = "http://lore-meilisearch:7700"
  search_key_file = "/etc/lore/secrets/search/search-key"
  index_key_file  = "/etc/lore/secrets/search/index-key"
}
