package services

const (
	BalanceThreshold = 0.01
	AmountTolerance  = 0.001
	RoundingFactor   = 100.0
)

const (
	RecentTransactionsLimit = 5
)

const (
	MinDescriptionLength = 3
	MaxDescriptionLength = 100
	MinGroupNameLength   = 2
	MaxGroupNameLength   = 50
)

// Google retires Gemini models about a year after release; check
// https://ai.google.dev/gemini-api/docs/deprecations when AI calls start returning 404.
const GeminiModel = "gemini-3.5-flash-lite"

const (
	GeneralRateLimit = 500
	AIRateLimit      = 8
)
