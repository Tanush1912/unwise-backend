package models

import (
	"time"
)

type User struct {
	// workaround: as in DashboardGroup, the balance in the group's default currency.
	Balance float64 `json:"balance"`
	ID      string  `json:"id" db:"id"`
	// Email never leaves the server. People in a group only see each other's names.
	Email         string     `json:"-" db:"email"`
	Name          string     `json:"name" db:"name"`
	AvatarURL     *string    `json:"avatar_url,omitempty" db:"avatar_url"`
	IsPlaceholder bool       `json:"is_placeholder" db:"is_placeholder"`
	ClaimedBy     *string    `json:"claimed_by,omitempty" db:"claimed_by"`
	ClaimedAt     *time.Time `json:"claimed_at,omitempty" db:"claimed_at"`
	CreatedAt     time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at" db:"updated_at"`
}

type Currency struct {
	Code   string `json:"code" db:"code"`
	Name   string `json:"name" db:"name"`
	Symbol string `json:"symbol" db:"symbol"`
}

type CurrencyAmount struct {
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
}

type GroupType string

const (
	GroupTypeTrip   GroupType = "TRIP"
	GroupTypeHome   GroupType = "HOME"
	GroupTypeCouple GroupType = "COUPLE"
	GroupTypeOther  GroupType = "OTHER"
)

type Group struct {
	ID   string    `json:"id" db:"id"`
	Name string    `json:"name" db:"name"`
	Type GroupType `json:"type" db:"type"`
	// IsTypePicked is false when nobody said what kind of group it is.
	IsTypePicked    bool      `json:"is_type_picked"`
	DefaultCurrency string    `json:"default_currency" db:"default_currency"`
	AvatarURL       *string   `json:"avatar_url,omitempty" db:"avatar_url"`
	CreatedAt       time.Time `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time `json:"updated_at" db:"updated_at"`
	MemberCount     int       `json:"member_count,omitempty" db:"member_count"`
	Members         []User    `json:"members,omitempty"`
	// Only filled in when a single group is loaded.
	DefaultSplit *DefaultSplit `json:"default_split,omitempty"`
	// Couples are pairs of members who settle together.
	Couples [][]string `json:"couples,omitempty"`
}

// DefaultSplit is how new bills in a group are split unless someone changes it. It stops applying
// when people join or leave, because nobody decided what their part is.
type DefaultSplit struct {
	Method string `json:"method"`
	// Weights are percentages, shares, or 1 for everyone in an equal split.
	Weights   map[string]float64 `json:"weights"`
	MemberIDs []string           `json:"member_ids"`
}

// Budget is what a group plans to spend between two dates, both included.
type Budget struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	From     string  `json:"from"`
	To       string  `json:"to"`
	// CountsEarlier includes bills from before the trip, such as a villa booked in advance.
	CountsEarlier bool `json:"counts_earlier"`
}

type BudgetStatus struct {
	Budget
	Spent float64 `json:"spent"`
	// Days is what was spent on each date.
	Days map[string]float64 `json:"days"`
	// IsEstimate means that other currencies were added at today's rates.
	IsEstimate bool `json:"is_estimate"`
}

type TransactionCategory string

const (
	TransactionCategoryExpense   TransactionCategory = "EXPENSE"
	TransactionCategoryRepayment TransactionCategory = "REPAYMENT"
	TransactionCategoryPayment   TransactionCategory = "PAYMENT"
)

type ExpenseType string

const (
	ExpenseTypeEqual       ExpenseType = "EQUAL"
	ExpenseTypePercentage  ExpenseType = "PERCENTAGE"
	ExpenseTypeShares      ExpenseType = "SHARES"
	ExpenseTypeItemized    ExpenseType = "ITEMIZED"
	ExpenseTypeExactAmount ExpenseType = "EXACT_AMOUNT"
)

type Expense struct {
	ID              string              `json:"id" db:"id"`
	GroupID         string              `json:"group_id" db:"group_id"`
	PaidByUserID    *string             `json:"paid_by_user_id,omitempty" db:"paid_by_user_id"`
	TotalAmount     float64             `json:"total_amount" db:"total_amount"`
	Currency        string              `json:"currency" db:"currency"`
	Description     string              `json:"description" db:"description"`
	ReceiptImageURL *string             `json:"receipt_image_url,omitempty" db:"receipt_image_url"`
	Type            ExpenseType         `json:"split_method" db:"type"`
	Category        TransactionCategory `json:"type" db:"category"`
	Tax             float64             `json:"tax" db:"tax"`
	CGST            float64             `json:"cgst" db:"cgst"`
	SGST            float64             `json:"sgst" db:"sgst"`
	ServiceCharge   float64             `json:"service_charge" db:"service_charge"`
	Explanation     *string             `json:"explanation,omitempty" db:"explanation"`
	CreatedAt       time.Time           `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at" db:"updated_at"`
	DateISO         time.Time           `json:"date_iso" db:"transaction_timestamp"`
	Date            string              `json:"date" db:"date_only"`
	Time            string              `json:"time" db:"time_only"`
	Splits          []ExpenseSplit      `json:"splits,omitempty"`
	Payers          []ExpensePayer      `json:"payers,omitempty"`
	ReceiptItems    []ReceiptItem       `json:"receipt_items,omitempty"`
	Adjustments     []Adjustment        `json:"adjustments,omitempty"`
	// RecurringID is set on bills that repeat or repeated.
	RecurringID *string `json:"recurring_id,omitempty"`
	// TabVersion is which version of the live tab this expense was made from.
	TabVersion *int `json:"-"`
	// KnowsSharedPlates is set by apps that count a shared plate once.
	KnowsSharedPlates bool `json:"-"`
}

// ExpenseVersion is a whole bill at one moment. Lists of people are lists and not maps, because
// someone who takes over a guest's place can then be on one twice.
type ExpenseVersion struct {
	Description     string              `json:"description"`
	Amount          float64             `json:"amount"`
	Currency        string              `json:"currency"`
	DateISO         time.Time           `json:"date_iso"`
	Date            string              `json:"date"`
	Time            string              `json:"time"`
	Type            ExpenseType         `json:"split_method"`
	Category        TransactionCategory `json:"category"`
	Payers          []VersionShare      `json:"payers"`
	Splits          []VersionShare      `json:"splits"`
	Items           []VersionItem       `json:"items"`
	Adjustments     []Adjustment        `json:"adjustments"`
	Tax             float64             `json:"tax"`
	CGST            float64             `json:"cgst"`
	SGST            float64             `json:"sgst"`
	ServiceCharge   float64             `json:"service_charge"`
	ReceiptImageURL *string             `json:"receipt_image_url"`
	RecurringID     *string             `json:"recurring_id,omitempty"`
	// ChosenCategory is only there on a deleted bill, to put it back with it.
	ChosenCategory string `json:"chosen_category,omitempty"`
}

// Expense makes a new bill that looks like this version.
func (v *ExpenseVersion) Expense(id, groupID string) (*Expense, []ExpenseSplit) {
	expense := &Expense{
		ID: id, GroupID: groupID, Description: v.Description, TotalAmount: v.Amount, Currency: v.Currency,
		DateISO: v.DateISO, Date: v.Date, Time: v.Time, Type: v.Type, Category: v.Category, ReceiptImageURL: v.ReceiptImageURL,
		Tax: v.Tax, CGST: v.CGST, SGST: v.SGST, ServiceCharge: v.ServiceCharge, Adjustments: v.Adjustments, RecurringID: v.RecurringID,
	}
	for _, p := range v.Payers {
		expense.Payers = append(expense.Payers, ExpensePayer{UserID: p.UserID, AmountPaid: p.Amount})
	}
	splits := []ExpenseSplit{}
	for _, share := range v.Splits {
		splits = append(splits, ExpenseSplit{UserID: share.UserID, Amount: share.Amount, Percentage: share.Percentage, Shares: share.Shares})
	}
	for _, item := range v.Items {
		line := ReceiptItem{Name: item.Name, Price: item.Price}
		for _, person := range item.People {
			line.Assignments = append(line.Assignments, ReceiptItemAssignment{UserID: person})
		}
		expense.ReceiptItems = append(expense.ReceiptItems, line)
	}
	return expense, splits
}

// RecurringBill is a bill that is added again every week, month or year.
type RecurringBill struct {
	ID       string          `json:"id"`
	GroupID  string          `json:"-"`
	UserID   string          `json:"user_id"`
	Every    string          `json:"every"`
	StartOn  time.Time       `json:"start_on"`
	NextOn   time.Time       `json:"next_on"`
	TimeZone string          `json:"-"`
	Bill     *ExpenseVersion `json:"bill"`
	Problem  string          `json:"problem"`
}

type VersionShare struct {
	UserID     string   `json:"user_id"`
	Amount     float64  `json:"amount"`
	Percentage *float64 `json:"percentage,omitempty"`
	Shares     *float64 `json:"shares,omitempty"`
}

type VersionItem struct {
	Name   string   `json:"name"`
	Price  float64  `json:"price"`
	People []string `json:"people"`
}

type ExpenseEvent struct {
	ID        string          `json:"id"`
	ExpenseID string          `json:"expense_id"`
	GroupID   string          `json:"-"`
	UserID    string          `json:"user_id"`
	Action    string          `json:"action"`
	Before    *ExpenseVersion `json:"before,omitempty"`
	After     *ExpenseVersion `json:"after,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

type ExpenseHistory struct {
	GroupID string `json:"group_id"`
	// Exists is false for a deleted bill.
	Exists bool `json:"exists"`
	// CreatedAt is all that is known about bills from before there was a history.
	CreatedAt *time.Time        `json:"created_at,omitempty"`
	Events    []ExpenseEvent    `json:"events"`
	Names     map[string]string `json:"names"`
}

// Adjustment is a discount, charge or tax on a bill.
type Adjustment struct {
	// Kind is "discount", "charge" or "tax".
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Amount is never negative. A discount lowers the bill.
	Amount float64 `json:"amount"`
	// Percent is set when a person entered one, and then decides the amount.
	Percent *float64 `json:"percent,omitempty"`
	// Items are positions on the bill. Nil means all of them.
	Items []int `json:"items"`
}

type ExpensePayer struct {
	// No screen needs what is left out, and there are a few of these for each bill.
	ID         string    `json:"-" db:"id"`
	ExpenseID  string    `json:"-" db:"expense_id"`
	UserID     string    `json:"user_id" db:"user_id"`
	AmountPaid float64   `json:"amount_paid" db:"amount_paid"`
	CreatedAt  time.Time `json:"-" db:"created_at"`
}

type Transaction struct {
	Expense
	PaidByUser      *User   `json:"paid_by_user,omitempty"`
	Type            string  `json:"type,omitempty"`
	UserShare       float64 `json:"user_share,omitempty"`
	UserNetAmount   float64 `json:"user_net_amount"`
	UserIsOwed      bool    `json:"user_is_owed,omitempty"`
	UserIsLent      bool    `json:"user_is_lent,omitempty"`
	UserIsPayer     bool    `json:"user_is_payer,omitempty"`
	UserIsRecipient bool    `json:"user_is_recipient,omitempty"`
}

type ExpenseSplit struct {
	// No screen needs what is left out, and there are a few of these for each bill.
	ID         string    `json:"-" db:"id"`
	ExpenseID  string    `json:"-" db:"expense_id"`
	UserID     string    `json:"user_id" db:"user_id"`
	Amount     float64   `json:"amount" db:"amount"`
	Percentage *float64  `json:"percentage,omitempty" db:"percentage"`
	Shares     *float64  `json:"shares,omitempty" db:"shares"`
	CreatedAt  time.Time `json:"-" db:"created_at"`
	UpdatedAt  time.Time `json:"-" db:"updated_at"`
	UserName   string    `json:"user_name,omitempty"`
}

type ReceiptItem struct {
	ID          string                  `json:"id" db:"id"`
	ExpenseID   string                  `json:"expense_id" db:"expense_id"`
	Name        string                  `json:"name" db:"name"`
	Price       float64                 `json:"price" db:"price"`
	Position    int                     `json:"-" db:"position"`
	CreatedAt   time.Time               `json:"created_at" db:"created_at"`
	Assignments []ReceiptItemAssignment `json:"assignments,omitempty"`
}

type ReceiptItemAssignment struct {
	ID            string    `json:"id" db:"id"`
	ReceiptItemID string    `json:"receipt_item_id" db:"receipt_item_id"`
	UserID        string    `json:"user_id" db:"user_id"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

type Balance struct {
	UserID       string  `json:"user_id"`
	OwedAmount   float64 `json:"owed_amount"`
	OwedToUserID *string `json:"owed_to_user_id,omitempty"`
}

type DebtEdge struct {
	FromUser UserInfo `json:"from_user"`
	ToUser   UserInfo `json:"to_user"`
	Amount   float64  `json:"amount"`
	Currency string   `json:"currency"`
	// Set on debts converted into one currency: the exact debts behind the estimate.
	Parts []Settlement `json:"parts,omitempty"`
}

type UserInfo struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url,omitempty"`
}

type GroupBalancesEdgeResponse struct {
	Debts []DebtEdge `json:"debts"`
}

type Settlement struct {
	FromUserID string  `json:"from_user_id"`
	ToUserID   string  `json:"to_user_id"`
	Amount     float64 `json:"amount"`
	Currency   string  `json:"currency"`
}

type ReceiptParseResult struct {
	Items         []ReceiptItemData `json:"items"`
	Adjustments   []Adjustment      `json:"adjustments"`
	Subtotal      float64           `json:"subtotal"`
	Tax           float64           `json:"tax"`
	CGST          float64           `json:"cgst"`
	SGST          float64           `json:"sgst"`
	ServiceCharge float64           `json:"service_charge"`
	Total         float64           `json:"total"`
	Currency      string            `json:"currency"`
	Place         string            `json:"place"`
	// Rounding is what the bill itself says it was rounded by.
	Rounding float64 `json:"rounding"`
	// Unsure means that what is printed does not explain the total, so a person has to look.
	Unsure bool `json:"unsure,omitempty"`
}

type ReceiptItemData struct {
	Name  string  `json:"name"`
	Price float64 `json:"price"`
}

type DashboardResponse struct {
	User           DashboardUserInfo   `json:"user"`
	Metrics        DashboardMetrics    `json:"metrics"`
	Groups         []DashboardGroup    `json:"groups"`
	RecentActivity []DashboardActivity `json:"recent_activity"`
}

type DashboardUserInfo struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url,omitempty"`
}

type DashboardMetrics struct {
	TotalNetBalance float64          `json:"total_net_balance"`
	TotalYouOwe     float64          `json:"total_you_owe"`
	TotalYouAreOwed float64          `json:"total_you_are_owed"`
	TotalBalances   []CurrencyAmount `json:"total_balances,omitempty"`
	BalancesOwed    []CurrencyAmount `json:"balances_owed,omitempty"`
	BalancesOwe     []CurrencyAmount `json:"balances_owe,omitempty"`
}

type DashboardGroup struct {
	// workaround: pages opened before the multi-currency release read this; remove once that is out everywhere.
	MyBalanceInGroup float64          `json:"my_balance_in_group"`
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	AvatarURL        *string          `json:"avatar_url,omitempty"`
	Currency         string           `json:"currency"`
	Balances         []CurrencyAmount `json:"balances"`
	LastActivityAt   time.Time        `json:"last_activity_at"`
	// IsSettled means the user can put this group away: they owe nothing, are owed nothing, and
	// the group has stopped adding bills.
	IsSettled bool `json:"is_settled"`
}

type Comment struct {
	ID        string            `json:"id" db:"id"`
	ExpenseID string            `json:"expense_id" db:"expense_id"`
	UserID    string            `json:"user_id" db:"user_id"`
	User      *User             `json:"user,omitempty"`
	Text      string            `json:"text" db:"text"`
	CreatedAt time.Time         `json:"created_at" db:"created_at"`
	Reactions []CommentReaction `json:"reactions,omitempty"`
}

type CommentReaction struct {
	ID        string    `json:"id" db:"id"`
	CommentID string    `json:"comment_id" db:"comment_id"`
	UserID    string    `json:"user_id" db:"user_id"`
	User      *User     `json:"user,omitempty"`
	Emoji     string    `json:"emoji" db:"emoji"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

type DashboardActivity struct {
	ID              string    `json:"id"`
	Description     string    `json:"description"`
	Amount          float64   `json:"amount"`
	Currency        string    `json:"currency"`
	Type            string    `json:"type"`
	ActionText      string    `json:"action_text"`
	ReceiptImageURL *string   `json:"receipt_image_url,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	Date            time.Time `json:"date"`
	// Day is the date as it was written down, whatever the time zone of who is looking.
	Day string `json:"day"`
	// UserNet is what the bill changed for this person: positive when they are owed.
	UserNet float64 `json:"user_net"`
	PaidBy  string  `json:"paid_by"`
	// IsInvolved is also true for a bill that changed nothing, like one that someone paid just for themselves.
	IsInvolved bool `json:"is_involved"`
}
type Friend struct {
	UserID    string    `json:"user_id" db:"user_id"`
	FriendID  string    `json:"friend_id" db:"friend_id"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

type FriendGroupBalance struct {
	GroupID   string  `json:"group_id"`
	GroupName string  `json:"group_name"`
	Currency  string  `json:"currency"`
	Amount    float64 `json:"amount"`
}

// Person is someone who can be added.
type Person struct {
	UserInfo
	// Email is what adds this person: the address that was searched for, or else their ID. It has this
	// name because older pages use it like that.
	Email string `json:"email"`
}

type FriendWithBalance struct {
	Person
	NetBalance    float64              `json:"net_balance"`
	Balances      []CurrencyAmount     `json:"balances,omitempty"`
	Groups        []DashboardGroup     `json:"groups"`
	GroupBalances []FriendGroupBalance `json:"group_balances"`
}

type DebtExplanation struct {
	TransactionID string `json:"transaction_id"`
	Explanation   string `json:"explanation"`
	// Who pays whom in this currency, just before and just after the entry.
	Before []DebtEdge `json:"before"`
	After  []DebtEdge `json:"after"`
}

type ExplanationRequest struct {
	TransactionID string `json:"transaction_id"`
}

// Award is a fun fact about a group, computed from its expenses.
type Award struct {
	Key     string   `json:"key"`
	Title   string   `json:"title"`
	Stat    string   `json:"stat"`
	UserIDs []string `json:"user_ids"`
	Date    string   `json:"date,omitempty"`
}

// Wrapped tells the story of a group's bills between two dates.
type Wrapped struct {
	// Offer is "ready" when the trip is clearly over, "ask" when someone should confirm that it
	// is, and empty when nothing should be offered.
	Offer string `json:"offer,omitempty"`
	// OfferKey changes with every new offer, so that people see each one once.
	OfferKey string `json:"offer_key,omitempty"`
	// GroupType is what someone picked, or what the bills look like. Empty when they do not say.
	GroupType GroupType `json:"group_type,omitempty"`
	Bills     int       `json:"bills"`
	// Everything below is missing when there are too few bills to say anything.
	*WrappedFacts
}

type WrappedFacts struct {
	From       string  `json:"from"`
	To         string  `json:"to"`
	Currency   string  `json:"currency"`
	IsEstimate bool    `json:"is_estimate"`
	Total      float64 `json:"total"`
	People     int     `json:"people"`
	// Days are whole months, like "2026-03", or years, like "2026", when the story is that long.
	Days []WrappedDay `json:"days"`
	// Night has every bill with its time when all of them are from one night.
	Night     []WrappedLine   `json:"night,omitempty"`
	WorstDay  string          `json:"worst_day,omitempty"`
	Payers    []WrappedPerson `json:"payers"`
	TopPayer  string          `json:"top_payer,omitempty"`
	Biggest   WrappedBill     `json:"biggest"`
	NeverPaid *WrappedPerson  `json:"never_paid,omitempty"`
}

type WrappedDay struct {
	Date   string  `json:"date"`
	Amount float64 `json:"amount"`
}

type WrappedPerson struct {
	UserID string `json:"user_id"`
	Bills  int    `json:"bills"`
}

type WrappedBill struct {
	Description string        `json:"description"`
	Date        string        `json:"date"`
	Amount      float64       `json:"amount"`
	Currency    string        `json:"currency"`
	Lines       []WrappedLine `json:"lines"`
}

// WrappedLine is an item from the receipt or, without a receipt, someone's share.
type WrappedLine struct {
	Time   string  `json:"time,omitempty"`
	Name   string  `json:"name,omitempty"`
	UserID string  `json:"user_id,omitempty"`
	Amount float64 `json:"amount"`
}

// Memory is what people want to remember about a bill.
type Memory struct {
	Place  string        `json:"place"`
	Note   string        `json:"note"`
	Photos []MemoryPhoto `json:"photos"`
}

type MemoryPhoto struct {
	ID     string `json:"id"`
	UserID string `json:"user_id"`
	// These links stop working after a day.
	URL      string `json:"url"`
	ThumbURL string `json:"thumb_url"`
}

// SharedGroup is what anyone with a group's link can see, without signing in. It must never
// contain email addresses, photos or comments.
type SharedGroup struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	AvatarURL *string        `json:"avatar_url,omitempty"`
	Currency  string         `json:"currency"`
	Members   []SharedMember `json:"members"`
	Debts     []DebtEdge     `json:"debts"`
	Bills     []SharedBill   `json:"bills"`
	// Suggestions are still waiting for a member to accept them.
	Suggestions []Suggestion `json:"suggestions"`
	HasOpenTab  bool         `json:"has_open_tab"`
	// HidesBills means that only joining is possible: there are no bills or balances in here.
	HidesBills bool       `json:"hides_bills"`
	Couples    [][]string `json:"couples"`
}

type SharedMember struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url,omitempty"`
	// IsGuest means nobody has signed in as this person yet.
	IsGuest bool `json:"is_guest"`
}

type SharedBill struct {
	ID          string             `json:"id"`
	Description string             `json:"description"`
	Amount      float64            `json:"amount"`
	Currency    string             `json:"currency"`
	Date        string             `json:"date"`
	IsPayment   bool               `json:"is_payment"`
	PaidBy      []string           `json:"paid_by"`
	Shares      map[string]float64 `json:"shares"`
	// Items are the lines of a receipt, in their order.
	Items []SharedItem `json:"items,omitempty"`
	// Claims are the positions of the items that a guest says they had.
	Claims  map[string][]int `json:"claims,omitempty"`
	Version time.Time        `json:"version"`
}

type SharedItem struct {
	Name   string   `json:"name"`
	Price  float64  `json:"price"`
	People []string `json:"people"`
}

// ItemClaim is what a guest says they had on a bill.
type ItemClaim struct {
	ExpenseID   string    `json:"expense_id"`
	UserID      string    `json:"user_id"`
	Description string    `json:"description"`
	Items       []int     `json:"items"`
	Version     time.Time `json:"version"`
	// SentAt tells it from what they said before or after.
	SentAt time.Time `json:"sent_at"`
}

// Suggestion is a bill proposed by someone who follows a group's link without signing in.
type Suggestion struct {
	ID          string    `json:"id"`
	SuggestedBy string    `json:"suggested_by"`
	PaidBy      string    `json:"paid_by"`
	Description string    `json:"description"`
	Amount      float64   `json:"amount"`
	Currency    string    `json:"currency"`
	CreatedAt   time.Time `json:"created_at"`
}

// SearchResult is a bill or payment found in any of the user's groups.
type SearchResult struct {
	ID          string  `json:"id"`
	GroupID     string  `json:"group_id"`
	GroupName   string  `json:"group_name"`
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"`
	Date        string  `json:"date"`
	PaidBy      string  `json:"paid_by"`
	// Item is the receipt line that matched, when the bill's own name did not.
	Item string `json:"item,omitempty"`
}

// Tab is a live count of what people are having while they are out.
type Tab struct {
	ID       string         `json:"id"`
	OpenedAt time.Time      `json:"opened_at"`
	Tiles    []TabTile      `json:"tiles"`
	Latest   []TabTap       `json:"latest"`
	People   []SharedMember `json:"people"`
	// Version goes up with every tap and every removal, so moving a drink counts as a change.
	Version int `json:"version"`
	// Recent holds the IDs of the latest requests that are already in the counts.
	Recent []string `json:"recent"`
}

type TabTile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
	// Kind is "food" or "drink".
	Kind string `json:"kind"`
	// Counts holds how many each person had, by user ID.
	Counts map[string]int `json:"counts"`
	// IsShared means that everyone on it shares one plate, so it was ordered as often as whoever had the most.
	IsShared bool `json:"is_shared"`
}

type TabTap struct {
	ID     string `json:"id"`
	TileID string `json:"tile_id"`
	UserID string `json:"user_id"`
}

// UncategorisedBill is a bill that nobody has said yet what it was for.
type UncategorisedBill struct {
	ID          string
	Description string
	Items       string
	// Chosen is what a person chose for a bill of the same name.
	Chosen string
}

type SpendingBill struct {
	ID          string `json:"id"`
	GroupID     string `json:"group_id"`
	Description string `json:"description"`
	Date        string `json:"date"`
	Currency    string `json:"currency"`
	Category    string `json:"category"`
	Repeats     bool   `json:"repeats"`
	// Share and Paid are in the currency of the whole answer.
	Share float64 `json:"share"`
	Paid  float64 `json:"paid"`
	// With is who else had a share.
	With []string `json:"with"`
}

// Spending is what one person spent in all of their groups.
type Spending struct {
	Currency string `json:"currency"`
	// IsEstimate means that other currencies were added at today's rates.
	IsEstimate bool           `json:"is_estimate"`
	Bills      []SpendingBill `json:"bills"`
	People     []UserInfo     `json:"people"`
}

// Ticket is something to show at a door, such as a boarding pass.
type Ticket struct {
	ID     string  `json:"id"`
	UserID string  `json:"user_id"`
	Title  string  `json:"title"`
	Day    *string `json:"day"`
	Pages  int     `json:"pages"`
	// People is who can see it besides the one who added it. Nil is everyone in the group.
	People []string `json:"people"`
	// URLs only work for a few minutes. The phone keeps the pictures.
	URLs []string `json:"urls"`
}
