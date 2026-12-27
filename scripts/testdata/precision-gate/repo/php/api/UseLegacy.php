<?php
namespace Api;

use Legacy\Target;

class UseLegacy {
    public function handle(): void {
        Target::Run();
    }
}
