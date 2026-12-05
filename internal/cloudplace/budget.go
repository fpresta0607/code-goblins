package cloudplace

// Running is how many of records count against place's budget: those at
// place still starting or working, on account when account is not "".
func Running(records []Record, place, account string) int {
	running := 0
	for _, record := range records {
		if record.Place == place && (account == "" || record.Account == account) && record.IsCounting() {
			running++
		}
	}
	return running
}
