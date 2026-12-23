package handler

import "testing"

func TestCityDistricts(t *testing.T) {
	for alias, want := range map[string]string{
		"Fakulteta": "Факултета", "КВ. КАМБАНИТЕ": "Камбаните", "Бели Брези": "Белите брези",
		"v.z.Simeonovo - Dragalevtsi": "в.з. Симеоново - Драгалевци", "village Pancharevo": "с. Панчарево",
		"Industrial Zone Slatina": "СПЗ Слатина", "Slatina": "Слатина", "Vrubnitsa": "Връбница", "Vrabnitsa 1": "Връбница 1",
	} {
		if got := cityName(alias); got != want {
			t.Errorf("%s became %s, expected %s", alias, got, want)
		}
	}
}
