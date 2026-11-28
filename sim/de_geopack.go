package sim

import _ "embed"

//go:embed data/de_wahlkreise_meta.json
var deWahlkreiseMetaRaw []byte

func init() {
	RegisterGeoPackJSON(GeoPackDE, deWahlkreiseMetaRaw)
}
