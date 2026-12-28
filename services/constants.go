package services

const (
	// Half a cent: anything that rounds to a cent counts.
	BalanceThreshold = 0.005
	AmountTolerance  = 0.001
	RoundingFactor   = 100.0
)

const (
	RecentTransactionsLimit = 5
)

const (
	MaxDescriptionLength = 100
	MinGroupNameLength   = 2
	MaxGroupNameLength   = 50
)

const (
	GeneralRateLimit = 500
	AIRateLimit      = 8
	// AddressRateLimit is for everything that tells whether an email address has an account.
	AddressRateLimit = 40
	// PublicRateLimit applies to pages that work without signing in.
	PublicRateLimit = 60
	// TabRateLimit is high because everyone at the table shares the same Wi-Fi address.
	TabRateLimit = 900
)
