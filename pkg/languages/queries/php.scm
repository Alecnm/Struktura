(class_declaration
  name: (name) @name.definition.class) @definition.class

(interface_declaration
  name: (name) @name.definition.interface) @definition.interface

(function_definition
  name: (name) @name.definition.function) @definition.function

(class_declaration
  name: (name) @method.receiver
  body: (declaration_list
    (method_declaration
      name: (name) @name.definition.function) @definition.function))

(interface_declaration
  name: (name) @method.receiver
  body: (declaration_list
    (method_declaration
      name: (name) @name.definition.function) @definition.function))

(trait_declaration
  name: (name) @method.receiver
  body: (declaration_list
    (method_declaration
      name: (name) @name.definition.function) @definition.function))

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
  object: (variable_name
    (name) @reference.qualifier)
  name: (name) @name.reference.call) @reference.call

(member_call_expression
  object: (member_access_expression
    object: (variable_name (name))
    name: (name) @reference.qualifier)
  name: (name) @name.reference.call) @reference.call

(const_declaration
  (const_element
    (name) @name.definition.constant)) @definition.constant

(property_declaration
  (property_element
    name: (variable_name
      (name) @name.definition.property))) @definition.property

; class/interface inheritance and type references
(class_declaration
  (base_clause (name) @name.reference.class)) @reference.class

(class_declaration
  (class_interface_clause (name) @name.reference.class)) @reference.class

(simple_parameter
  type: (named_type (name) @name.reference.class)) @reference.class

(property_promotion_parameter
  type: (named_type (name) @name.reference.class)) @reference.class

(property_declaration
  type: (named_type (name) @name.reference.class)) @reference.class

(method_declaration
  return_type: (named_type (name) @name.reference.class)) @reference.class

(function_definition
  return_type: (named_type (name) @name.reference.class)) @reference.class

; parameter and property type bindings for receiver disambiguation
(simple_parameter
  type: (named_type (name) @type.binding.type)
  name: (variable_name (name) @type.binding.name)) @type.binding

(property_promotion_parameter
  type: (named_type (name) @type.binding.type)
  name: (variable_name (name) @type.binding.name)) @type.binding

(property_declaration
  type: (named_type (name) @type.binding.type)
  (property_element
    name: (variable_name (name) @type.binding.name))) @type.binding
