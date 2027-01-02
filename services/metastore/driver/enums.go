package driver

// EnumNames lists the Service input enums in protobuf number order.
func EnumNames() map[string][]string {
	return map[string][]string{
		"tier":                                 {"TIER_UNSPECIFIED", "DEVELOPER", "ENTERPRISE"},
		"databaseType":                         {"DATABASE_TYPE_UNSPECIFIED", "MYSQL", "SPANNER"},
		"releaseChannel":                       {"RELEASE_CHANNEL_UNSPECIFIED", "CANARY", "STABLE"},
		"telemetryConfig.logFormat":            {"LOG_FORMAT_UNSPECIFIED", "LEGACY", "JSON"},
		"hiveMetastoreConfig.endpointProtocol": {"ENDPOINT_PROTOCOL_UNSPECIFIED", "THRIFT", "GRPC"},
		"maintenanceWindow.dayOfWeek": {
			"DAY_OF_WEEK_UNSPECIFIED", "MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY",
		},
		"scalingConfig.instanceSize": {"INSTANCE_SIZE_UNSPECIFIED", "EXTRA_SMALL", "SMALL", "MEDIUM", "LARGE", "EXTRA_LARGE"},
	}
}
