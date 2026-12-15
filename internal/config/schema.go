package config

import "github.com/hashicorp/hcl/v2"

// The structs below mirror the file block for block. gohcl decodes into
// them and rejects unknown attributes and blocks. Values that need a
// positioned diagnostic after decode carry their range, and durations
// stay expressions until build evaluates them.

type fileSchema struct {
	Apps       []appBlock       `hcl:"app,block"`
	Scopes     []scopeBlock     `hcl:"scope,block"`
	Sync       *syncBlock       `hcl:"sync,block"`
	Visibility *visibilityBlock `hcl:"visibility,block"`
	Store      *storeBlock      `hcl:"store,block"`
	Retention  *retentionBlock  `hcl:"retention,block"`
	Admins     *adminsBlock     `hcl:"admins,block"`
	SignIn     *signInBlock     `hcl:"signin,block"`
	Tokens     *tokensBlock     `hcl:"tokens,block"`
	Actions    *actionsBlock    `hcl:"actions,block"`
	Search     *searchBlock     `hcl:"search,block"`
}

type searchBlock struct {
	URL                string    `hcl:"url"`
	URLRange           hcl.Range `hcl:"url,attr_value_range"`
	SearchKeyFile      *string   `hcl:"search_key_file,optional"`
	SearchKeyFileRange hcl.Range `hcl:"search_key_file,attr_value_range"`
	IndexKeyFile       *string   `hcl:"index_key_file,optional"`
	IndexKeyFileRange  hcl.Range `hcl:"index_key_file,attr_value_range"`
}

type actionsBlock struct {
	Enabled           *bool     `hcl:"enabled,optional"`
	ReviewFooter      *string   `hcl:"review_footer,optional"`
	ReviewFooterRange hcl.Range `hcl:"review_footer,attr_value_range"`
}

type appBlock struct {
	Name                   string    `hcl:"name,label"`
	AppID                  int64     `hcl:"app_id"`
	AppIDRange             hcl.Range `hcl:"app_id,attr_value_range"`
	ClientID               *string   `hcl:"client_id,optional"`
	Endpoint               *string   `hcl:"endpoint,optional"`
	EndpointRange          hcl.Range `hcl:"endpoint,attr_value_range"`
	PrivateKeyFile         string    `hcl:"private_key_file"`
	PrivateKeyFileRange    hcl.Range `hcl:"private_key_file,attr_value_range"`
	ClientSecretFile       *string   `hcl:"client_secret_file,optional"`
	ClientSecretFileRange  hcl.Range `hcl:"client_secret_file,attr_value_range"`
	WebhookSecretFile      *string   `hcl:"webhook_secret_file,optional"`
	WebhookSecretFileRange hcl.Range `hcl:"webhook_secret_file,attr_value_range"`
	DefRange               hcl.Range `hcl:",def_range"`
}

type scopeBlock struct {
	Owner        string    `hcl:"owner,label"`
	App          string    `hcl:"app"`
	AppRange     hcl.Range `hcl:"app,attr_value_range"`
	Include      []string  `hcl:"include,optional"`
	IncludeRange hcl.Range `hcl:"include,attr_value_range"`
	Exclude      []string  `hcl:"exclude,optional"`
	ExcludeRange hcl.Range `hcl:"exclude,attr_value_range"`
	Archived     *bool     `hcl:"archived,optional"`
	Forks        *bool     `hcl:"forks,optional"`
	DefRange     hcl.Range `hcl:",def_range"`
}

type syncBlock struct {
	BackfillSince      *string        `hcl:"backfill_since,optional"`
	BackfillSinceRange hcl.Range      `hcl:"backfill_since,attr_value_range"`
	CommentBodies      *bool          `hcl:"comment_bodies,optional"`
	Debounce           hcl.Expression `hcl:"debounce,optional"`
	RepairEvery        hcl.Expression `hcl:"repair_every,optional"`
	GracePeriod        hcl.Expression `hcl:"grace_period,optional"`
}

type visibilityBlock struct {
	MaxAge hcl.Expression `hcl:"max_age,optional"`
}

type storeBlock struct {
	MigratorDSNFile      *string   `hcl:"migrator_dsn_file,optional"`
	MigratorDSNFileRange hcl.Range `hcl:"migrator_dsn_file,attr_value_range"`
	WriterDSNFile        *string   `hcl:"writer_dsn_file,optional"`
	WriterDSNFileRange   hcl.Range `hcl:"writer_dsn_file,attr_value_range"`
	APIDSNFile           *string   `hcl:"api_dsn_file,optional"`
	APIDSNFileRange      hcl.Range `hcl:"api_dsn_file,attr_value_range"`
}

type retentionBlock struct {
	Deliveries    hcl.Expression `hcl:"deliveries,optional"`
	EventPayloads hcl.Expression `hcl:"event_payloads,optional"`
}

type signInBlock struct {
	App         *string        `hcl:"app,optional"`
	AppRange    hcl.Range      `hcl:"app,attr_value_range"`
	Logins      []string       `hcl:"logins,optional"`
	LoginsRange hcl.Range      `hcl:"logins,attr_value_range"`
	Orgs        []string       `hcl:"orgs,optional"`
	OrgsRange   hcl.Range      `hcl:"orgs,attr_value_range"`
	SessionTTL  hcl.Expression `hcl:"session_ttl,optional"`
	DefRange    hcl.Range      `hcl:",def_range"`
}

type tokensBlock struct {
	KeyFile      *string       `hcl:"key_file,optional"`
	KeyFileRange hcl.Range     `hcl:"key_file,attr_value_range"`
	Transit      *transitBlock `hcl:"transit,block"`
	DefRange     hcl.Range     `hcl:",def_range"`
}

type transitBlock struct {
	Address        string           `hcl:"address"`
	AddressRange   hcl.Range        `hcl:"address,attr_value_range"`
	Mount          *string          `hcl:"mount,optional"`
	Key            string           `hcl:"key"`
	KeyRange       hcl.Range        `hcl:"key,attr_value_range"`
	TokenFile      *string          `hcl:"token_file,optional"`
	TokenFileRange hcl.Range        `hcl:"token_file,attr_value_range"`
	Kubernetes     *kubernetesBlock `hcl:"kubernetes,block"`
	CAFile         *string          `hcl:"ca_file,optional"`
	CAFileRange    hcl.Range        `hcl:"ca_file,attr_value_range"`
	DefRange       hcl.Range        `hcl:",def_range"`
}

type kubernetesBlock struct {
	Mount        *string   `hcl:"mount,optional"`
	MountRange   hcl.Range `hcl:"mount,attr_value_range"`
	Role         string    `hcl:"role"`
	RoleRange    hcl.Range `hcl:"role,attr_value_range"`
	JWTFile      *string   `hcl:"jwt_file,optional"`
	JWTFileRange hcl.Range `hcl:"jwt_file,attr_value_range"`
}

type adminsBlock struct {
	Logins      []string  `hcl:"logins"`
	LoginsRange hcl.Range `hcl:"logins,attr_value_range"`
}
