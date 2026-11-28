package sim

import _ "embed"

//go:embed data/fr_circonscriptions_meta.json
var frCirconscriptionsMetaRaw []byte

func init() {
	RegisterGeoPackJSON(GeoPackFR, frCirconscriptionsMetaRaw)
}
