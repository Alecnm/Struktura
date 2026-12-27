<?php
namespace Api;

use Core\Target;

class UseCore {
    public function handle(): void {
        Target::Run();
    }
}
