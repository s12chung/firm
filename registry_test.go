package firm

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type registryParent struct {
	Primitive int
	Child     registryChild
}

type registryChild struct{}

type registryNotFoundTest struct{}

type cycleParent struct {
	Child *cycleChild
}

type cycleChild struct {
	Parent *cycleParent
}

type cycleSelfRef struct {
	Child *cycleSelfRef
}

type cycleSelfSlice struct {
	Name     string
	Children []cycleSelfSlice
}

type cycleSliceParent struct {
	Children []cycleSliceChild
}

type cycleSliceChild struct {
	Parent *cycleSliceParent
}

// cycleCustomVldr wraps a Rule like RuleVldr, exposing its rules via AllRules()
type cycleCustomVldr struct{ Rule }

func (c cycleCustomVldr) ValidateAny(data any) ErrorMap { return ImplValidateAny(c, false, data) }

func (c cycleCustomVldr) ValidateMerge(value reflect.Value, key string, errorMap ErrorMap) {
	ImplValidateMerge(value, key, errorMap, []Rule{c.Rule})
}

func (c cycleCustomVldr) AllRules() []Rule { return []Rule{c.Rule} }

// cycleOpaqueVldr is like cycleCustomVldr, but without AllRules()
type cycleOpaqueVldr struct{ Rule }

func (c cycleOpaqueVldr) ValidateAny(data any) ErrorMap { return ImplValidateAny(c, false, data) }

func (c cycleOpaqueVldr) ValidateMerge(value reflect.Value, key string, errorMap ErrorMap) {
	ImplValidateMerge(value, key, errorMap, []Rule{c.Rule})
}

// cycleSelfLister's AllRules() returns itself--a custom RuleLister cycle, cut by maxRecursionDepth
type cycleSelfLister struct{}

func (c cycleSelfLister) AllRules() []Rule { return []Rule{c} }

func (c cycleSelfLister) ValidateValue(_ reflect.Value) ErrorMap { return nil }

func (c cycleSelfLister) TypeCheck(_ reflect.Type) *RuleTypeError { return nil }

func TestRegistry_RegisterType(t *testing.T) {
	require := require.New(t)

	registry := &Registry{}
	require.NoError(registry.RegisterType(NewDefinition[registryParent]().
		Validates(RuleMap{"Child": {registry.Backed()}}).
		ValidatesSelf(presentRule{})))

	registryParentType := reflect.TypeFor[registryParent]()
	registryChildType := reflect.TypeFor[registryChild]()
	typeToValidator := map[reflect.Type]*ValueAnyVldr{
		registryParentType: {
			typ: registryParentType,
			rules: []Rule{presentRule{},
				FieldsAnyVldr{typ: registryParentType, ruleMap: map[string][]Rule{
					// stamped at registration with the field's type
					"Child": {RegistryBacker{Registry: registry, typ: registryChildType}},
				}, fieldIndices: map[string][]int{"Child": {1}}},
			}},
	}
	require.Equal(typeToValidator, registry.typeToValidator)

	require.NoError(registry.RegisterType(NewDefinition[registryChild]()))
	typeToValidator[registryChildType] = &ValueAnyVldr{typ: registryChildType, rules: []Rule{}}
	require.Equal(typeToValidator, registry.typeToValidator)

	require.Equal(errors.New("RegisterType() with type firm.registryParent already exists"),
		registry.RegisterType(NewDefinition[registryParent]().ValidatesSelf(presentRule{})))
}

type registryInt int

func TestRegistry_RegisterType_NonStruct(t *testing.T) {
	require := require.New(t)

	registry := &Registry{}
	require.NoError(registry.RegisterType(NewDefinition[registryInt]().ValidatesSelf(presentRule{})))

	valid := registryInt(1)
	testValidateAll(t, registry, valid, nil)
	testValidateAll(t, registry, &valid, nil)

	invalid := registryInt(0)
	testValidateAll(t, registry, invalid, presentRuleError(""), presentRuleKey)
	testValidateAll(t, registry, &invalid, presentRuleError(""), presentRuleKey)
}

func notFoundError(data any) ErrorMap {
	value := indirect(reflect.ValueOf(data))
	errorMap := ErrorMap{}
	key := typeName(value)
	if value.Type() == nilValueType {
		key = "" // nilType stand-ins are not named
	}
	DefaultValidator.ValidateMerge(value, key, errorMap)
	return errorMap.ToNil()
}

// nolint:funlen // a bunch of test cases
func TestRegistry_ValidateAll(t *testing.T) {
	type testCase struct {
		name       string
		definition *Definition
		data       func() registryParent

		expectedKeySuffix string
		err               *TemplateError
	}
	tcs := []testCase{
		{
			name:              "self",
			definition:        NewDefinition[registryParent]().ValidatesSelf(presentRule{}),
			data:              func() registryParent { return registryParent{} },
			expectedKeySuffix: presentRuleKey,
			err:               presentRuleError(""),
		},
		{
			name: "field_Primitive",
			definition: NewDefinition[registryParent]().Validates(RuleMap{
				"Primitive": {presentRule{}},
			}),
			data:              func() registryParent { return registryParent{} },
			expectedKeySuffix: "Primitive.presentRule",
			err:               presentRuleError(""),
		},
		{
			name:              "not_found",
			definition:        NewDefinition[registryParent]().ValidatesSelf(presentRule{}),
			expectedKeySuffix: "NotFound",
		},
		{
			name: "not_found_field_Primitive",
			definition: NewDefinition[registryParent]().Validates(RuleMap{
				"Primitive": {presentRule{}},
			}),
			expectedKeySuffix: "NotFound",
		},
		{
			name:       "invalid",
			definition: NewDefinition[registryParent]().ValidatesSelf(presentRule{}),
			data:       nil,
		},
		{
			name:       "typed_nil",
			definition: NewDefinition[registryParent]().ValidatesSelf(presentRule{}),
		},
		{
			name:       "typed_nil_not_nil_self",
			definition: NewDefinition[registryParent]().ValidatesSelf(presentRule{}).NotNilSelf(),
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			require := require.New(t)

			registry := &Registry{}
			require.NoError(registry.RegisterType(tc.definition))

			if tc.name == "invalid" {
				require.Equal(notFoundError(nilType{}), registry.ValidateAny(nil))
				var data any
				require.Equal(notFoundError(&data), registry.ValidateAny(&data))
				return
			}
			if tc.name == "typed_nil" {
				var data *registryParent
				// the typed nil is skipped by default, and errors with the NotNilSelf() variant
				require.Nil(registry.ValidateAny(data))
				return
			}
			if tc.name == "typed_nil_not_nil_self" {
				var data *registryParent
				require.Equal(ErrNilPointer(), registry.ValidateAny(data))
				return
			}
			if strings.HasPrefix(tc.name, "not_found") {
				data := registryNotFoundTest{}
				require.Equal(notFoundError(data), registry.ValidateAny(data))
				require.Equal(notFoundError(&data), registry.ValidateAny(&data))

				notFoundTemplateError := &TemplateError{
					Template:       "type, {{.ValueTypeName}}, not found in Registry",
					TemplateFields: map[string]string{"ValueTypeName": typeName(reflect.ValueOf(data))},
				}
				testValidateAllFull(t, true, registry, data, notFoundTemplateError, tc.expectedKeySuffix)
				testValidateAllFull(t, true, registry, &data, notFoundTemplateError, tc.expectedKeySuffix)
				return
			}
			data := tc.data()
			testValidateAll(t, registry, data, tc.err, tc.expectedKeySuffix)
			testValidateAll(t, registry, &data, tc.err, tc.expectedKeySuffix)
		})
	}
}

func TestRegistry_DefaultedValidator(t *testing.T) {
	require := require.New(t)

	registry := &Registry{}
	require.NoError(registry.RegisterType(NewDefinition[registryParent]().ValidatesSelf(presentRule{})))
	expected, err := ValueAnyWithErr(reflect.TypeFor[registryParent](), presentRule{})
	require.NoError(err)
	require.Equal(&expected, registry.DefaultedValidator(reflect.TypeFor[registryParent]()))

	notFoundType := reflect.TypeOf(nil)
	require.Equal(DefaultValidator, registry.DefaultedValidator(notFoundType))

	type anyType struct{}
	registry.DefaultValidator = ValueVldr[anyType]{}
	require.Equal(registry.DefaultValidator, registry.DefaultedValidator(notFoundType))
}

func TestRegistry_Validator(t *testing.T) {
	registry := &Registry{}
	require.NoError(t, registry.RegisterType(NewDefinition[registryParent]().ValidatesSelf(presentRule{})))
	testParentValidator, err := ValueAnyWithErr(reflect.TypeFor[registryParent](), presentRule{})
	require.NoError(t, err)

	tcs := []struct {
		name     string
		data     any
		expected Validator
	}{
		{name: "normal", data: registryParent{}, expected: &testParentValidator},
		{name: "pointer", data: &registryParent{}, expected: &testParentValidator},
		{name: "not_found", data: registryNotFoundTest{}},
		{name: "not_found_pointer", data: &registryNotFoundTest{}},
		{name: "nil_validator", data: Validator(nil)},
		{name: "pure_nil", data: nil},
		{name: "zero", data: 0},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			require := require.New(t)
			require.Equal(tc.expected, registry.Validator(reflect.TypeOf(tc.data)))
		})
	}
}

type multiPtrParent struct {
	Ptr  ***Child
	Ptrs *[]**Child
}

// nolint:funlen // a bunch of test cases
func TestMultiPtr_ValidateAll(t *testing.T) {
	registry := &Registry{}
	require.NoError(t, registry.RegisterType(NewDefinition[multiPtrParent]().Validates(RuleMap{
		"Ptr":  {presentRule{}, registry.Backed()},
		"Ptrs": {presentRule{}, Elems[[]**Child](registry.Backed())},
	})))
	require.NoError(t, registry.RegisterType(NewDefinition[Child]().Validates(RuleMap{
		"Validates": {presentRule{}},
	})))

	// valid
	good := Child{Validates: "ok"}
	pGood := &good
	ppGood := &pGood

	// empty
	empty := Child{}
	pEmpty := &empty
	ppEmpty := &pEmpty

	var nilChild *Child
	pNil := &nilChild
	ppNil := &pNil

	tcs := []struct {
		name        string
		data        any
		keySuffixes []string
	}{
		{name: "Child___valid", data: &ppGood},
		{name: "Child___empty", data: &ppEmpty,
			keySuffixes: []string{"Validates"}},

		{name: "Parent___valid", data: multiPtrParent{Ptr: &ppGood, Ptrs: &[]**Child{ppGood}}},
		{name: "Parent___empty", data: multiPtrParent{},
			// the nil Ptr and Ptrs pointers are skipped and never reach the rules
			keySuffixes: nil},
		{name: "Parent___Ptr_empty", data: multiPtrParent{Ptr: &ppEmpty, Ptrs: &[]**Child{ppGood}},
			keySuffixes: []string{"Ptr", "Ptr.Validates"}},
		{name: "Parent__Ptr_nil", data: multiPtrParent{Ptr: ppNil, Ptrs: &[]**Child{ppGood}},
			// the nil Child behind the pointers is skipped and never reaches the rules
			keySuffixes: nil},
		{name: "Parent___Ptrs_mixed", data: multiPtrParent{Ptr: &ppGood, Ptrs: &[]**Child{nil, ppEmpty}},
			// the nil element is skipped, while the empty child surfaces errors
			keySuffixes: []string{"Ptrs.[1].Validates"}},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			testValidateAllKeys(t, registry, tc.data, joinAll(tc.keySuffixes, presentRuleKey), nil)
		})
	}
}

type registryNotNil struct {
	Str string
	Pt  *registryChild
}

// nolint:funlen // a bunch of test cases
func TestRegistry_NotNil(t *testing.T) {
	expected := ErrorMap{}
	expected.Merge("firm.registryNotNil.Pt", ErrNilPointer())

	tcs := []struct {
		name       string
		definition *Definition
		data       registryNotNil
	}{
		{
			// NotNil() before Validates()--ordering does not matter
			name: "before_validates",
			definition: NewDefinition[registryNotNil]().NotNil("Pt").Validates(RuleMap{
				"Str": {presentRule{}},
				"Pt":  {},
			}),
			data: registryNotNil{Str: "ok"},
		},
		{
			// without a RuleMap, the NotNil fields are added with no rules
			name:       "no_rule_map",
			definition: NewDefinition[registryNotNil]().NotNil("Pt"),
			data:       registryNotNil{Str: "not_ok"},
		},
		{
			// NotNil fields missing from the RuleMap are added with no rules
			name: "missing_from_rule_map",
			definition: NewDefinition[registryNotNil]().Validates(RuleMap{
				"Str": {presentRule{}},
			}).NotNil("Pt"),
			data: registryNotNil{Str: "not_ok"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			require := require.New(t)

			registry := &Registry{}
			require.NoError(registry.RegisterType(tc.definition))
			require.Equal(expected, valueless(registry.ValidateAny(tc.data)))
			require.Nil(registry.ValidateAny(registryNotNil{Str: "ok", Pt: &registryChild{}}))
		})
	}
	// unknown or unexported fields error at RegisterType()
	errTcs := []struct {
		name       string
		definition *Definition
		err        string
	}{
		{
			name: "unknown_field",
			definition: NewDefinition[registryNotNil]().Validates(RuleMap{
				"Str": {presentRule{}},
			}).NotNil("Nope"),
			err: "RegisterType() with type firm.registryNotNil: NotNil: field, Nope, not found in type: firm.registryNotNil",
		},
		{
			name:       "unexported_field",
			definition: NewDefinition[Child]().NotNil("private"),
			err:        "RegisterType() with type firm.Child: NotNil: field, private, is unexported in type: firm.Child",
		},
	}
	for _, tc := range errTcs {
		t.Run(tc.name, func(t *testing.T) {
			require.EqualError(t, (&Registry{}).RegisterType(tc.definition), tc.err)
		})
	}
}

func TestRegistryBacker(t *testing.T) {
	registry := &Registry{}
	require.NoError(t, registry.RegisterType(NewDefinition[registryParent]().ValidatesSelf(presentRule{})))

	parentType := reflect.TypeFor[registryParent]()
	tcs := []struct {
		name      string
		validator Validator
	}{
		{
			// unstamped backers have no type, so the data's own type routes the validation
			name:      "unstamped",
			validator: registry.Backed(),
		},
		{
			// wrapping in RuleVldr leaves the backer unstamped
			name:      "rule_vldr_unstamped",
			validator: RuleVldr{Rule: registry.Backed()},
		},
		{
			// stamped backers route by their stamped type
			name:      "stamped",
			validator: RegistryBacker{Registry: registry, typ: parentType},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			testValidateAll(t, tc.validator, registryParent{}, presentRuleError(""), presentRuleKey)
		})
	}

	notFoundTcs := []struct {
		name   string
		backer RegistryBacker

		// ValidateAny() on an unregistered type and on nil
		validateNotFound ErrorMap
		validateNil      ErrorMap
	}{
		{
			name:             "unstamped_not_found",
			backer:           registry.Backed(),
			validateNotFound: notFoundError(registryNotFoundTest{}),
			validateNil:      notFoundError(nilType{}),
		},
		{
			// registryNotFoundTest is unregistered, so the stamped type routes, not the data's own type
			name:   "stamped_not_found",
			backer: RegistryBacker{Registry: registry, typ: parentType},
			validateNotFound: ErrorMap{"TypeCheck": NewRuleTypeError(
				"ValueAnyVldr", reflect.TypeFor[registryNotFoundTest](), "is not matching type "+parentType.String(),
			).TemplateError()},
		},
	}
	for _, tc := range notFoundTcs {
		t.Run(tc.name, func(t *testing.T) {
			require := require.New(t)

			require.Equal(tc.validateNotFound, tc.backer.ValidateAny(registryNotFoundTest{}))
			require.Equal(tc.validateNil, tc.backer.ValidateAny(nil))
		})
	}
}

func TestRegistryBacker_TypeCheck(t *testing.T) {
	registry := &Registry{}
	require.NoError(t, registry.RegisterType(NewDefinition[registryParent]().ValidatesSelf(presentRule{})))

	parentType := reflect.TypeFor[registryParent]()
	tcs := []struct {
		name         string
		backer       RegistryBacker
		expectedType reflect.Type
		typ          reflect.Type // the type TypeCheck() checks against
		expectedErr  *RuleTypeError
	}{
		{
			name:         "unstamped",
			backer:       registry.Backed(),
			expectedType: nil,
			// unstamped backers delegate TypeCheck to the Registry
			typ: reflect.TypeFor[registryNotFoundTest](),
		},
		{
			name:         "stamped",
			backer:       RegistryBacker{Registry: registry, typ: parentType},
			expectedType: parentType,
			// TypeCheck checks against the stamped type
			typ: parentType,
		},
		{
			name:         "stamped_mismatch",
			backer:       RegistryBacker{Registry: registry, typ: parentType},
			expectedType: parentType,
			typ:          reflect.TypeFor[registryNotFoundTest](),
			expectedErr: NewRuleTypeError("RegistryBacker", reflect.TypeFor[registryNotFoundTest](),
				"is not matching type "+parentType.String()),
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			require := require.New(t)

			// Type() returns the stamped type, nil when unstamped
			require.Equal(tc.expectedType, tc.backer.Type())
			require.Equal(tc.expectedErr, tc.backer.TypeCheck(tc.typ))
		})
	}
}

// nolint:funlen // a bunch of test cases
func TestRegistry_RegisterType_Recursion(t *testing.T) {
	cycleError := func(typ string) string {
		return "RegisterType() with type firm." + typ + ": " +
			"Registry: type, firm." + typ + ", ValidatesSelf() recurses back to itself via RegistryBacker"
	}

	t.Run("self_rule", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		err := registry.RegisterType(NewDefinition[cycleSelfRef]().ValidatesSelf(registry.Backed()))
		require.EqualError(err, cycleError("cycleSelfRef"))
	})

	t.Run("other_registry_rule", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		// a different Registry terminates, so allow
		require.NoError(registry.RegisterType(NewDefinition[registryChild]().ValidatesSelf((&Registry{}).Backed())))
	})

	t.Run("fields", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		// the edge to the not-yet-registered cycleParent terminates the walk, so allow
		require.NoError(registry.RegisterType(NewDefinition[cycleChild]().
			Validates(RuleMap{"Parent": {registry.Backed()}})))
		// the backer is nested in the Child field, so the cycle is allowed
		require.NoError(registry.RegisterType(NewDefinition[cycleParent]().
			Validates(RuleMap{"Child": {registry.Backed()}})))
	})

	t.Run("self_reference", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		// the backer is nested in a field rule, so the self-reference is allowed
		require.NoError(registry.RegisterType(NewDefinition[cycleSelfRef]().
			Validates(RuleMap{"Child": {registry.Backed()}})))
	})

	t.Run("elems", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		require.NoError(registry.RegisterType(NewDefinition[cycleSliceChild]().
			Validates(RuleMap{"Parent": {registry.Backed()}})))
		// the backer is nested in Elems, so the cycle is allowed
		require.NoError(registry.RegisterType(NewDefinition[cycleSliceParent]().
			Validates(RuleMap{"Children": {Elems[[]cycleSliceChild](registry.Backed())}})))
	})

	t.Run("recurses_self", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		require.NoError(registry.RegisterType(NewDefinition[cycleSelfSlice]().
			Validates(RuleMap{
				"Name":     {presentRule{}},
				"Children": {Elems[[]cycleSelfSlice](registry.Backed())},
			})))

		require.Nil(registry.ValidateAny(cycleSelfSlice{
			Name:     "ok",
			Children: []cycleSelfSlice{{Name: "child", Children: []cycleSelfSlice{{Name: "grandchild"}}}},
		}))

		data := cycleSelfSlice{Name: "ok", Children: []cycleSelfSlice{{Name: ""}}}
		testValidateAll(t, registry, data, presentRuleError(""), "Children.[0].Name."+presentRuleKey)
	})

	t.Run("recurses_self_mutual", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		require.NoError(registry.RegisterType(NewDefinition[cycleChild]().
			Validates(RuleMap{"Parent": {registry.Backed()}})))
		// both backers are nested in fields, so the closing type registers
		require.NoError(registry.RegisterType(NewDefinition[cycleParent]().
			Validates(RuleMap{"Child": {registry.Backed()}})))

		require.Nil(registry.ValidateAny(&cycleParent{Child: &cycleChild{Parent: &cycleParent{}}}))
	})

	t.Run("custom_validator", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		require.NoError(registry.RegisterType(NewDefinition[cycleChild]().
			Validates(RuleMap{"Parent": {registry.Backed()}})))
		// AllRules() exposes the wrapped Fields validator's backer to the cycle check — nested, so allowed
		require.NoError(registry.RegisterType(NewDefinition[cycleParent]().
			Validates(RuleMap{"Child": {cycleCustomVldr{Rule: Fields[cycleChild](RuleMap{"Parent": {registry.Backed()}})}}})))
	})

	t.Run("custom_validator_without_all_rules", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		require.NoError(registry.RegisterType(NewDefinition[cycleChild]().
			Validates(RuleMap{"Parent": {registry.Backed()}})))
		// without AllRules(), the wrapped validator is opaque to the cycle check
		require.NoError(registry.RegisterType(NewDefinition[cycleParent]().
			Validates(RuleMap{"Child": {cycleOpaqueVldr{Rule: Fields[cycleChild](RuleMap{"Parent": {registry.Backed()}})}}})))
	})

	t.Run("custom_rule_lister_cycle", func(t *testing.T) {
		require := require.New(t)
		registry := &Registry{}
		err := registry.RegisterType(NewDefinition[cycleSelfLister]().ValidatesSelf(cycleSelfLister{}))
		require.EqualError(err, "RegisterType() with type firm.cycleSelfLister: "+
			"Registry: recursion check exceeds depth 100 on type, firm.cycleSelfLister--"+
			"check for a cycle in a custom RuleLister's AllRules()")
	})
}

// nolint:funlen // a bunch of test cases
func TestRegistryBacker_Stamping(t *testing.T) {
	registry := &Registry{}
	require.NoError(t, registry.RegisterType(NewDefinition[registryChild]().ValidatesSelf(presentRule{})))
	// KeyValuesAnyWithErr stamps key-value pair rules as the Map type itself, so it is registered by the Map type.
	// Keys() is used, as a key-value pair is a non-nil Map with only 1 key-value pair, so presentRule would always pass on "itself"
	require.NoError(t, registry.RegisterType(NewDefinition[map[registryChild]registryChild]().
		ValidatesSelf(Keys[map[registryChild]registryChild](presentRule{}))))

	childBacker := []Rule{RegistryBacker{Registry: registry, typ: reflect.TypeFor[registryChild]()}}
	mapBacker := []Rule{RegistryBacker{Registry: registry, typ: reflect.TypeFor[map[registryChild]registryChild]()}}

	tcs := []struct {
		name string
		// the Validator and the rules holding the backer, per constructor
		newValidator  func() (Validator, []Rule, error)
		expectedRules []Rule
		data          any
		keySuffixes   []string
	}{
		{name: "fields", data: registryParent{}, keySuffixes: []string{joinKeys("Child", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := FieldsAnyWithErr(reflect.TypeFor[registryParent](), RuleMap{"Child": {registry.Backed()}})
				return v, v.ruleMap["Child"], err
			}},
		{name: "fields_ptr", data: registryParent{}, keySuffixes: []string{joinKeys("Child", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := FieldsAnyWithErr(reflect.TypeFor[*registryParent](), RuleMap{"Child": {registry.Backed()}})
				return v, v.ruleMap["Child"], err
			}},
		{name: "elems", data: []registryChild{{}}, keySuffixes: []string{joinKeys("[0]", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := ElemsAnyWithErr(reflect.TypeFor[[]registryChild](), registry.Backed())
				return v, v.elementRules, err
			}},
		{name: "elems_ptr", data: []registryChild{{}}, keySuffixes: []string{joinKeys("[0]", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := ElemsAnyWithErr(reflect.TypeFor[*[]registryChild](), registry.Backed())
				return v, v.elementRules, err
			}},
		{name: "value", data: registryChild{}, keySuffixes: []string{presentRuleKey},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := ValueAnyWithErr(reflect.TypeFor[registryChild](), registry.Backed())
				return v, v.rules, err
			}},
		{name: "value_ptr", data: registryChild{}, keySuffixes: []string{presentRuleKey},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := ValueAnyWithErr(reflect.TypeFor[*registryChild](), registry.Backed())
				return v, v.rules, err
			}},
		{name: "keys", data: map[registryChild]registryChild{{}: {}}, keySuffixes: []string{joinKeys("[{}]", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := KeysAnyWithErr(reflect.TypeFor[map[registryChild]registryChild](), registry.Backed())
				return v, v.keyRules, err
			}},
		{name: "keys_ptr", data: map[registryChild]registryChild{{}: {}}, keySuffixes: []string{joinKeys("[{}]", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := KeysAnyWithErr(reflect.TypeFor[*map[registryChild]registryChild](), registry.Backed())
				return v, v.keyRules, err
			}},
		{name: "values", data: map[registryChild]registryChild{{}: {}}, keySuffixes: []string{joinKeys("[{}]", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := ValuesAnyWithErr(reflect.TypeFor[map[registryChild]registryChild](), registry.Backed())
				return v, v.valueRules, err
			}},
		{name: "values_ptr", data: map[registryChild]registryChild{{}: {}}, keySuffixes: []string{joinKeys("[{}]", presentRuleKey)},
			expectedRules: childBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := ValuesAnyWithErr(reflect.TypeFor[*map[registryChild]registryChild](), registry.Backed())
				return v, v.valueRules, err
			}},
		{name: "key_values", data: map[registryChild]registryChild{{}: {}}, keySuffixes: []string{joinKeys("[{}].[{}]", presentRuleKey)},
			expectedRules: mapBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := KeyValuesAnyWithErr(reflect.TypeFor[map[registryChild]registryChild](), registry.Backed())
				return v, v.keyValueRules, err
			}},
		{name: "key_values_ptr", data: map[registryChild]registryChild{{}: {}}, keySuffixes: []string{joinKeys("[{}].[{}]", presentRuleKey)},
			expectedRules: mapBacker,
			newValidator: func() (Validator, []Rule, error) {
				v, err := KeyValuesAnyWithErr(reflect.TypeFor[*map[registryChild]registryChild](), registry.Backed())
				return v, v.keyValueRules, err
			}},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			require := require.New(t)

			validator, rules, err := tc.newValidator()
			require.NoError(err)
			require.Equal(tc.expectedRules, rules)

			// the stamped backer resolves through the Registry at validation time
			testValidateAll(t, validator, tc.data, presentRuleError(""), tc.keySuffixes...)
		})
	}
}
