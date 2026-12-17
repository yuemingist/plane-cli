package cli

import "strings"

// Local request schemas describe the write serializers, not their GET projections.
// Only nested JSON settings and user-defined property values have dynamic keys.
type fields = map[string]any

const uuidPattern = `[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}`

func object(props fields, required ...string) fields {
	s := fields{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}
func text(max int) fields {
	s := fields{"type": "string"}
	if max > 0 {
		s["maxLength"] = max
	}
	return s
}
func nonempty(max int) fields { s := text(max); s["pattern"] = `\S`; return s }
func intRange(minimum, maximum int) fields {
	return fields{"type": "integer", "minimum": minimum, "maximum": maximum}
}
func boolean() fields                 { return fields{"type": "boolean"} }
func dynamicMap() fields              { return fields{"type": "object", "additionalProperties": true} }
func nullable(s fields) fields        { s["type"] = []string{s["type"].(string), "null"}; return s }
func choices(values ...string) fields { return fields{"type": "string", "enum": values} }
func priority() fields                { return choices("urgent", "high", "medium", "low", "none") }
func calendarDate() fields {
	return fields{"type": "string", "format": "date", "pattern": `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`}
}
func uuidField() fields {
	return fields{"type": "string", "format": "uuid", "pattern": "^" + uuidPattern + "$"}
}
func arrayOf(item fields, min, max int) fields {
	s := fields{"type": "array", "items": item, "minItems": min}
	if max > 0 {
		s["maxItems"] = max
	}
	return s
}
func ids(min, max int) fields { return arrayOf(uuidField(), min, max) }
func boolFields(keys string) fields {
	p := fields{}
	for _, k := range strings.Fields(keys) {
		p[k] = boolean()
	}
	return p
}
func propertyValues() fields {
	return fields{"type": "object", "propertyNames": uuidField(), "maxProperties": 100, "additionalProperties": true}
}
func writeObject(name string, props fields, required ...string) fields {
	if strings.HasSuffix(name, " update") {
		required = nil
	}
	s := object(props, required...)
	s["minProperties"] = 1
	return s
}

func issueBody(name string, epic bool) fields {
	p := fields{"name": nonempty(255), "description_html": text(0), "priority": priority(), "state": uuidField(), "parent": nullable(uuidField()), "estimate_point": nullable(uuidField()), "type_id": nullable(uuidField()), "point": nullable(intRange(0, 12)), "start_date": nullable(calendarDate()), "target_date": nullable(calendarDate()), "external_source": nullable(text(255)), "external_id": nullable(text(255)), "issue_property_values": propertyValues()}
	if strings.HasSuffix(name, " create") {
		p["is_draft"] = boolean()
	}
	if epic {
		// EpicViewSet delegates to App's IssueCreateSerializer, not API IssueSerializer.
		delete(p, "issue_property_values")
		p["assignee_ids"], p["label_ids"] = ids(0, 0), ids(0, 0)
		p["description_json"], p["state_id"], p["parent_id"] = dynamicMap(), nullable(uuidField()), nullable(uuidField())
		p["sort_order"], p["type"] = fields{"type": "number"}, uuidField()
	} else {
		p["assignees"], p["labels"] = ids(0, 0), ids(0, 0)
	}
	return writeObject(name, p, "name")
}

// customBodySchema follows the S3 serializers and the S4–S6 bridge views.
// Missing entries mean no body. The projection checks required bodies at build time.
func customBodySchema(name string) fields {
	switch name {
	case "sticky create", "sticky update":
		return writeObject(name, fields{"name": nullable(text(0)), "description_html": text(0), "description": dynamicMap(), "logo_props": dynamicMap(), "color": nullable(text(255)), "background_color": nullable(text(255)), "sort_order": fields{"type": "number"}})
	case "work-item set-milestone":
		return object(fields{"milestone_id": nullable(uuidField())}, "milestone_id")
	case "work-item-type create", "work-item-type update":
		return writeObject(name, fields{"name": nonempty(255), "description": text(0), "logo_props": dynamicMap(), "is_active": boolean()}, "name")
	case "work-item-type set-states":
		return object(fields{"state_ids": ids(0, 0)}, "state_ids")
	case "epic create", "epic update":
		return issueBody(name, true)
	case "epic set-work-items":
		return object(fields{"sub_issue_ids": ids(0, 0)}, "sub_issue_ids")
	case "workflow set-transitions":
		group := object(fields{"from_state": uuidField(), "to_states": ids(0, 0)}, "from_state", "to_states")
		return object(fields{"transitions": arrayOf(group, 0, 0)}, "transitions")
	case "issue-property create", "issue-property update":
		p := fields{"name": nonempty(255), "description": text(0), "settings": dynamicMap(), "is_required": boolean(), "is_active": boolean(), "default_value": fields{"description": "由 property_type 决定的 JSON 值"}, "sort_order": fields{"type": "number"}}
		if name == "issue-property create" {
			p["property_type"] = fields{"type": "string", "enum": []string{"text", "decimal", "option", "boolean", "date", "member", "rich_text", "url"}, "description": "属性类型（创建后不可变更）"}
		}
		return writeObject(name, p, "name", "property_type")
	case "issue-property bind":
		return object(fields{"property_ids": ids(0, 0)}, "property_ids")
	case "work-item set-property-values":
		return object(fields{"values": propertyValues()}, "values")
	case "work-item bulk-edit":
		changes := writeObject(name, fields{"state_id": uuidField(), "priority": priority(), "assignee_ids": ids(0, 0), "label_ids": ids(0, 0), "start_date": nullable(calendarDate()), "target_date": nullable(calendarDate())})
		return object(fields{"issue_ids": ids(1, 200), "fields": changes}, "issue_ids", "fields")
	case "work-item bulk-archive", "work-item bulk-delete":
		return object(fields{"issue_ids": ids(1, 0)}, "issue_ids")
	case "work-item bulk-copy", "work-item bulk-transfer":
		req := []string{"issue_ids"}
		if name == "work-item bulk-transfer" {
			req = append(req, "target_project_id")
		}
		return object(fields{"issue_ids": ids(1, 200), "target_project_id": uuidField()}, req...)
	case "work-item vote":
		return object(fields{"vote": fields{"type": "integer", "enum": []int{-1, 1}}}, "vote")
	case "project set-sla":
		targets := fields{}
		for _, k := range []string{"urgent", "high", "medium", "low", "none"} {
			targets[k] = object(fields{"response_hours": nullable(intRange(1, 8760)), "resolution_hours": nullable(intRange(1, 8760))}, "response_hours", "resolution_hours")
		}
		return object(fields{"enabled": boolean(), "targets": object(targets)}, "enabled", "targets")
	case "saved-view create", "saved-view update", "workspace-view create":
		p := fields{"name": nonempty(255), "description": text(0), "filters": dynamicMap(), "display_filters": dynamicMap(), "display_properties": dynamicMap(), "rich_filters": dynamicMap(), "logo_props": dynamicMap(), "sort_order": fields{"type": "number"}}
		if name != "workspace-view create" {
			p["access"] = intRange(0, 1)
		}
		return writeObject(name, p, "name")
	case "saved-view share-set":
		return object(fields{"member_ids": ids(0, 200)}, "member_ids")
	case "page-template create":
		return object(fields{"name": nonempty(255), "description": text(1000), "page_title": text(255), "description_html": nonempty(0)}, "name", "description_html")
	case "page-template instantiate":
		return object(fields{"name": text(255), "project_id": nullable(uuidField()), "collection_id": nullable(uuidField()), "parent_id": nullable(uuidField()), "access": intRange(0, 1)})
	case "project-template create":
		return projectTemplateSchema()
	case "project-template instantiate":
		return object(fields{"name": text(255), "identifier": nonempty(12), "description": text(2000), "cover_image": nullable(text(1000)), "network": networkField(), "project_lead": nullable(uuidField())}, "identifier")
	case "notification default-view-set":
		filters := boolFields("snoozed archived read")
		filters["type"] = object(boolFields("assigned created subscribed"))
		filters["entity"] = choices("all", "page", "issue")
		return writeObject(name, fields{"default_tab": choices("all", "mentions"), "default_order_by": choices("-created_at", "created_at", "-updated_at", "updated_at", "unread"), "default_filters": object(filters)})
	case "notification preference-set":
		return writeObject(name, boolFields("property_change state_change comment mention issue_completed due_date_reminder_email"))
	case "user profile-set":
		return userPreferencesSchema()
	case "reminder set":
		return writeObject(name, fields{"enabled": boolean(), "lead_days": intRange(1, 7), "in_app_enabled": boolean(), "email_enabled": boolean()})
	case "worklog create", "worklog update":
		return writeObject(name, fields{"duration_minutes": intRange(1, 2147483647), "date": calendarDate(), "description": text(255)}, "duration_minutes", "date")
	case "dashboard create", "dashboard clone", "dashboard add-widget", "dashboard widget-data":
		return dashboardSchema(name)
	case "export work-items":
		return object(fields{"provider": choices("csv", "xlsx", "json"), "project": ids(0, 0), "multiple": boolean(), "rich_filters": dynamicMap()}, "provider")
	case "export worklogs":
		return object(fields{"provider": choices("csv", "xlsx"), "project_ids": ids(1, 0), "member_ids": ids(1, 0), "locale": choices("en", "zh-CN"), "date_from": calendarDate(), "date_to": calendarDate()}, "provider")
	case "automation create", "automation update":
		return automationSchema(name)
	case "recurrence set":
		return object(fields{"enabled": fields{"type": "boolean", "const": true, "description": "必须为 true；暂停请设 paused=true，取消请使用 delete"}, "paused": boolean(), "frequency": choices("daily", "weekly", "monthly"), "interval": intRange(1, 2147483647), "weekly_by_days": arrayOf(intRange(0, 6), 0, 7), "monthly_by_date": nullable(intRange(1, 31)), "end_date": nullable(calendarDate())}, "enabled", "frequency", "interval")
	case "webhook create", "webhook update":
		p := boolFields("is_active project issue module cycle issue_comment")
		p["url"] = fields{"type": "string", "pattern": `^https?://[^\s]+$`, "maxLength": 1024}
		p["version"] = text(50)
		return writeObject(name, p, "url")
	}
	return nil
}

func networkField() fields { return fields{"type": "integer", "enum": []int{0, 2}} }
func projectTemplateSchema() fields {
	state := object(fields{"name": nonempty(255), "description": text(0), "color": nonempty(255), "group": choices("backlog", "unstarted", "started", "completed", "cancelled"), "default": boolean()}, "name", "group", "color")
	label := object(fields{"name": nonempty(255), "color": nonempty(255), "description": text(0)}, "name", "color")
	issueType := object(fields{"issue_type_id": uuidField(), "name": nonempty(255), "description": text(0)})
	starter := object(fields{"name": nonempty(255), "priority": priority(), "state_name": text(255), "label_names": arrayOf(text(255), 0, 0), "description_html": text(0), "description": text(0)}, "name")
	features := object(boolFields("cycle_view module_view issue_views_view page_view intake_view is_time_tracking_enabled is_parallel_cycles_enabled is_milestone_enabled"))
	return object(fields{"name": nonempty(255), "description": text(2000), "default_project_name": text(255), "default_project_description": text(2000), "cover_image": nullable(text(1000)), "network": networkField(), "is_issue_type_enabled": boolean(), "features": features, "states_config": arrayOf(state, 1, 0), "labels_config": arrayOf(label, 0, 0), "issue_types_config": arrayOf(issueType, 0, 0), "starter_items_config": arrayOf(starter, 0, 0)}, "name", "states_config")
}
func userPreferencesSchema() fields {
	p := boolFields("is_app_rail_docked is_tour_completed is_onboarded has_billing_address is_smooth_cursor_enabled submit_on_enter is_mobile_onboarded mobile_timezone_auto_set is_navigation_tour_completed has_marketing_email_consent is_subscribed_to_changelog")
	for _, k := range strings.Fields("theme onboarding_step mobile_onboarding_step goals product_tour") {
		p[k] = dynamicMap()
	}
	for _, k := range strings.Fields("language background_color company_name billing_address_country") {
		p[k] = text(255)
	}
	p["billing_address"], p["calendar_show_weekends"], p["last_workspace_id"] = nullable(dynamicMap()), nullable(boolean()), nullable(uuidField())
	p["role"], p["use_case"] = nullable(text(300)), nullable(text(0))
	p["notification_view_mode"], p["start_of_the_week"] = choices("full", "compact"), intRange(0, 6)
	return writeObject("user profile-set", p)
}
func automationSchema(name string) fields {
	stateTrigger := object(fields{"type": choices("state_changed"), "state_id": uuidField()}, "state_id")
	eventTrigger := object(fields{"type": choices("issue_created", "assignee_changed", "comment_created")}, "type")
	trigger := fields{"oneOf": []fields{stateTrigger, eventTrigger}}
	condition := object(fields{"issue_type_id": nullable(uuidField()), "priority": fields{"type": []string{"string", "null"}, "enum": []any{"urgent", "high", "medium", "low", "none", nil}}})
	action := fields{"oneOf": []fields{
		object(fields{"type": choices("add_label"), "label_id": uuidField()}, "type", "label_id"),
		object(fields{"type": choices("set_property"), "property_id": uuidField(), "option_id": nonempty(0)}, "type", "property_id", "option_id"),
		object(fields{"type": choices("notify_assignees")}, "type"),
	}}
	return writeObject(name, fields{"name": nonempty(255), "enabled": boolean(), "trigger": trigger, "condition": condition, "actions": arrayOf(action, 1, 20)}, "name", "trigger", "actions")
}
func dashboardSchema(name string) fields {
	filters := fields{"date_from": calendarDate(), "date_to": calendarDate(), "priorities": arrayOf(priority(), 1, 0), "state_groups": arrayOf(choices("backlog", "unstarted", "started", "completed", "cancelled", "triage"), 1, 0)}
	for _, key := range strings.Fields("project_ids state_ids assignee_ids cycle_ids module_ids label_ids created_by_ids") {
		filters[key] = ids(1, 50)
	}
	switch name {
	case "dashboard create":
		return object(fields{"name": nonempty(120), "description": text(2000), "project_ids": ids(1, 50), "visibility": choices("private", "workspace"), "filters": object(filters)}, "name", "project_ids")
	case "dashboard clone":
		return object(fields{"name": nonempty(120)})
	case "dashboard widget-data":
		return object(fields{"filters": object(filters), "per_page": intRange(1, 50), "cursor": nonempty(0)})
	}
	axes := strings.Fields("project assignee cycle module state state_group priority type")
	metric := choices("issue_count", "completed_count", "started_count", "open_count")
	variants := []fields{}
	for _, kind := range strings.Fields("bar line pie counter stats 2d_table work_item_table") {
		config := fields{"metric": metric}
		var required []string
		switch kind {
		case "counter":
		case "2d_table":
			config["rows_by"], config["columns_by"] = choices(axes...), choices(axes...)
			config["row_limit"], config["column_limit"] = intRange(1, 20), intRange(1, 20)
			required = []string{"rows_by", "columns_by"}
		case "work_item_table":
			config = fields{"columns": arrayOf(choices("project", "state", "state_group", "priority", "assignees", "created_at", "target_date"), 0, 7), "page_size": intRange(1, 50)}
		default:
			config["group_by"], config["limit"] = choices(axes...), intRange(1, 50)
			if kind != "stats" {
				required = []string{"group_by"}
			}
			if kind == "pie" || kind == "stats" {
				config["limit"] = intRange(1, 20)
			}
			if kind == "pie" {
				config["variant"] = choices("pie", "donut")
			}
			if kind == "line" {
				config["group_by"] = choices(append(axes, "created_date")...)
				config["interval"] = choices("day", "week", "month")
			}
		}
		variants = append(variants, fields{"properties": fields{"type": choices(kind), "config": object(config, required...)}})
	}
	s := object(fields{"type": choices("bar", "line", "pie", "counter", "stats", "2d_table", "work_item_table"), "title": nonempty(120), "filters": object(filters), "config": fields{"type": "object"}}, "type", "title", "config")
	s["oneOf"] = variants
	return s
}
