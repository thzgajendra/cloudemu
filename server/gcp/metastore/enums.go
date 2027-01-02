package metastore

import (
	"github.com/stackshy/cloudemu/v2/server/wire/gcpenum"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

// enumFields translates GAPIC numeric enums only at declared Service paths.
func enumFields() gcpenum.Fields {
	fields := gcpenum.Fields{}

	for path, names := range msdriver.EnumNames() {
		values := map[int32]string{}

		var number int32

		for _, name := range names {
			values[number] = name
			number++
		}

		fields[path] = gcpenum.Enum{Type: path, Names: values}
	}

	return fields
}
