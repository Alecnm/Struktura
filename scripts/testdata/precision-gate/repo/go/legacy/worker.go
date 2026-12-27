package legacy

func Run(input string) string {
	return Target(input) + Encode(input)
}
