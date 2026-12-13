package characteristics

import (
	"log/slog"

	"github.com/brutella/hap/characteristic"
	"github.com/waynezhang/homekit-proxy/internal/config"
)

type parseFunc func(v string) any
type convertFunc func(v any) string
type cConstructorFunc func(config.CharacteristicsConfig) *characteristic.C

var parserMap = map[string]parseFunc{}
var converterMap = map[string]convertFunc{}
var cConstructorMap = map[string]cConstructorFunc{}

func NewCharacteristic(cc config.CharacteristicsConfig) *characteristic.C {
	fn := cConstructorMap[cc.Type]
	if fn == nil {
		slog.Error("[C Constructor] No C Constructor found", "type", cc.Type)
		return nil
	}

	return fn(cc)
}

func ParseValueFromCommandLine(v string, typ string) any {
	fn := parserMap[typ]
	if fn == nil {
		slog.Error("[Parser] No parser found", "type", typ)
		return nil
	}

	return fn(v)
}

func ConvertValueToCommandLine(v any, typ string) string {
	if v == nil {
		return "" // no value yet
	}
	fn := converterMap[typ]
	if fn == nil {
		slog.Error("[Converter] No converter found", "type", typ)
		return ""
	}

	return fn(v)
}

func registerCConstructor(typ string, fn cConstructorFunc) {
	cConstructorMap[typ] = fn
}

func registerConverterFromCommandLine(typ string, fn parseFunc) {
	parserMap[typ] = fn
}

func registerConverterToCommandLine(typ string, fn convertFunc) {
	converterMap[typ] = fn
}
