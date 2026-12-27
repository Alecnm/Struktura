(class_declaration
  name: (name) @name.definition.class) @definition.class

(interface_declaration
  name: (name) @name.definition.interface) @definition.interface

(function_definition
  name: (name) @name.definition.function) @definition.function

(method_declaration
  name: (name) @name.definition.function) @definition.function

(object_creation_expression
  [
    (qualified_name (name) @name.reference.class)
    (variable_name (name) @name.reference.class)
  ]) @reference.class

(function_call_expression
  function: [
    (qualified_name (name) @name.reference.call)
    (variable_name (name)) @name.reference.call
  ]) @reference.call

(namespace_use_declaration
  (namespace_use_clause
    (qualified_name) @import.module .)) @import.spec

(namespace_use_declaration
  (namespace_use_clause
    (qualified_name) @import.module
    alias: (name) @import.alias)) @import.spec

(scoped_call_expression
  scope: (name) @reference.qualifier
  name: (name) @name.reference.call) @reference.call

(scoped_call_expression
  scope: (qualified_name) @reference.qualifier
  name: (name) @name.reference.call) @reference.call

(member_call_expression
  name: (name) @name.reference.call) @reference.call

(const_declaration
  (const_element
    (name) @name.definition.constant)) @definition.constant

(property_declaration
  (property_element
    name: (variable_name
      (name) @name.definition.property))) @definition.property
