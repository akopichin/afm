package assistants

import (
	"reflect"
	"strings"

	"github.com/akopichin/afm/contracts/jsonstrict"
)

// Models write free-text fields as a string or a list of lines; both are accepted, other shapes are errors.

// textField also accepts a list, joined with newlines.
type textField string

func (f *textField) UnmarshalJSON(data []byte) error {
	lines, err := jsonstrict.StringOrList(data, reflect.TypeFor[string]())
	if err != nil {
		return err
	}
	*f = textField(strings.Join(lines, "\n"))
	return nil
}

// textListField also accepts a single string.
type textListField []string

func (f *textListField) UnmarshalJSON(data []byte) error {
	lines, err := jsonstrict.StringOrList(data, reflect.TypeFor[[]string]())
	if err != nil {
		return err
	}
	*f = lines
	return nil
}
