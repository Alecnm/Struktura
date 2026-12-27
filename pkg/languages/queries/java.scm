(class_declaration
  name: (identifier) @name.definition.class) @definition.class

(class_declaration
  name: (identifier) @method.receiver
  body: (class_body
    (method_declaration
      name: (identifier) @name.definition.method) @definition.method))

(interface_declaration
  name: (identifier) @name.definition.interface) @definition.interface

(interface_declaration
  name: (identifier) @type.definition.owner
  body: (interface_body
    (method_declaration
      name: (identifier) @name.definition.method) @definition.method))

(import_declaration
  (scoped_identifier
    name: (identifier) @import.alias) @import.module) @import.spec

(import_declaration
  (identifier) @import.module) @import.spec

(method_invocation
  object: (identifier) @reference.qualifier
  name: (identifier) @name.reference.call) @reference.call

(method_invocation
  name: (identifier) @name.reference.call
  !object) @reference.call

(type_list
  (type_identifier) @name.reference.implementation) @reference.implementation

(object_creation_expression
  type: (type_identifier) @name.reference.class) @reference.class

(superclass (type_identifier) @name.reference.class) @reference.class

(formal_parameter
  type: (type_identifier) @type.binding.type
  name: (identifier) @type.binding.name) @type.binding

(local_variable_declaration
  type: (type_identifier) @type.binding.type
  declarator: (variable_declarator
    name: (identifier) @type.binding.name)) @type.binding
