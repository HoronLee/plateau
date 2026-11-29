package data

import (
	"fmt"

	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
)

func enumQueryConverter[E ~int32](field string, toStorage func(E) (string, error)) func(corecrud.FilterValue) (any, error) {
	return func(value corecrud.FilterValue) (any, error) {
		num, ok := value.EnumNumber()
		if !ok {
			return nil, fmt.Errorf("%s filter requires enum value", field)
		}
		return toStorage(E(num))
	}
}

func enumCursorConverter[E ~int32](field string, fromStorage func(string) (E, error)) func(any) (any, error) {
	return func(raw any) (any, error) {
		stored, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%s cursor value is %T, want string", field, raw)
		}
		enumVal, err := fromStorage(stored)
		if err != nil {
			return nil, err
		}
		return int64(enumVal), nil
	}
}

func enumValueConverter[E ~int32](field string, fromStorage func(string) (E, error)) crudmapper.TypeConverter {
	var zero E
	return crudmapper.TypeConverter{
		SrcType: "",
		DstType: zero,
		Fn: func(source any) (any, error) {
			val, ok := source.(string)
			if !ok {
				return nil, fmt.Errorf("%s is %T", field, source)
			}
			return fromStorage(val)
		},
	}
}

func enumPtrConverter[E ~int32](field string, fromStorage func(string) (E, error)) crudmapper.TypeConverter {
	return crudmapper.TypeConverter{
		SrcType: "",
		DstType: (*E)(nil),
		Fn: func(source any) (any, error) {
			val, ok := source.(string)
			if !ok {
				return nil, fmt.Errorf("%s is %T", field, source)
			}
			enumVal, err := fromStorage(val)
			if err != nil {
				return nil, err
			}
			return &enumVal, nil
		},
	}
}

func boolPtrConverter(field string) crudmapper.TypeConverter {
	return crudmapper.TypeConverter{
		SrcType: false,
		DstType: (*bool)(nil),
		Fn: func(source any) (any, error) {
			val, ok := source.(bool)
			if !ok {
				return nil, fmt.Errorf("%s is %T", field, source)
			}
			return &val, nil
		},
	}
}
