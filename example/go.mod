module example

go 1.26.3

require (
	golang.org/x/text v0.38.0
	integrace.local v0.0.0
)

require github.com/shopspring/decimal v1.4.0 // indirect

// integrace.local není (zatím) publikovaný modul — bere se ze sourozeneckého
// adresáře ../integrace. Až půjde framework na git pod reálnou cestou,
// přepni require na tu cestu + verzi a tenhle replace odstraň.
replace integrace.local => ../integrace
