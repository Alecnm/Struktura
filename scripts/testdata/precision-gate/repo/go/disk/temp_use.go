package disk

func UseTemp(t *Temp, value string) error {
	return t.Save(value)
}
