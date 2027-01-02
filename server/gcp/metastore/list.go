package metastore

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	cerrors "github.com/stackshy/cloudemu/v2/errors"
	"github.com/stackshy/cloudemu/v2/internal/pagination"
	"github.com/stackshy/cloudemu/v2/server/wire/gcpfilter"
	"github.com/stackshy/cloudemu/v2/server/wire/gcplist"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

const (
	createTimeField = "createTime"
	updateTimeField = "updateTime"
)

type serviceRow struct {
	body json.RawMessage
	key  []string
}

// servicePage filters before pagination so a token advances through matching services.
func servicePage(all []msdriver.Resource, q url.Values) ([]json.RawMessage, string, error) {
	size, err := gcplist.PageSize(q.Get("pageSize"), defaultPageSize)
	if err != nil {
		return nil, "", err
	}

	filter, err := gcpfilter.CompileAIP(q.Get("filter"))
	if err != nil {
		return nil, "", cerrors.New(cerrors.InvalidArgument, "invalid filter")
	}

	order, err := parseOrder(q.Get("orderBy"))
	if err != nil {
		return nil, "", err
	}

	rows := make([]serviceRow, 0, len(all))

	for i := range all {
		raw, e := toResourceJSON(&all[i])
		if e != nil {
			return nil, "", cerrors.New(cerrors.Internal, e.Error())
		}

		if filter.Match(raw) {
			rows = append(rows, serviceRow{raw, order.key(&all[i])})
		}
	}

	key := func(row serviceRow) []string { return row.key }

	page, err := pagination.KeyedPage(rows, key, order.compare, q.Get("pageToken"), min(size, maxPageSize))
	if err != nil {
		return nil, "", cerrors.New(cerrors.InvalidArgument, "invalid pageToken")
	}

	items := make([]json.RawMessage, 0, len(page.Items))
	for _, row := range page.Items {
		items = append(items, row.body)
	}

	return items, page.NextPageToken, nil
}

type serviceOrder []gcplist.OrderTerm

// parseOrder decodes the scalar Service fields available as sort keys.
func parseOrder(raw string) (serviceOrder, error) {
	return gcplist.ParseOrderBy(raw, "name", createTimeField, updateTimeField, "tier", "state", "port",
		"network", "databaseType", "releaseChannel", "uid", "deletionProtection")
}

// key adds the full resource name to break ties across locations and pages.
func (o serviceOrder) key(r *msdriver.Resource) []string {
	name := resourceName(r.Project, r.Location, r.ID)
	key := make([]string, 0, len(o)+1)

	for _, term := range o {
		value := string(r.Fields[term.Field])

		switch term.Field {
		case "name":
			value = name
		case createTimeField:
			value = pagination.IntPosition(r.CreateTime.UnixNano())
		case updateTimeField:
			value = pagination.IntPosition(r.UpdateTime.UnixNano())
		case "port":
			n, _ := strconv.ParseInt(value, 10, 32)
			value = pagination.IntPosition(n)
		}

		key = append(key, value)
	}

	return append(key, name)
}

func (o serviceOrder) compare(a, b []string) int {
	for i := 0; i < min(len(a), len(b)); i++ {
		if n := strings.Compare(a[i], b[i]); n != 0 {
			if i < len(o) && o[i].Desc {
				return -n
			}

			return n
		}
	}

	return len(a) - len(b)
}
