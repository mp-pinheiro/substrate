package gate

var NativeRuns = map[string]RunFn{
	"05-unclaimed-source.sh": check05Unclaimed,
	commentsCheck:            check10Comments,
	proseCheck:               check11Prose,
	skippedTestsCheck:        check12SkippedTests,
	"15-tracking.sh":         check15Tracking,
	"30-budgets.sh":          check30Budgets,
	"40-data-validity.sh":    check40DataValidity,
}
