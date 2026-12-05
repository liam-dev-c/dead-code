package com.example.api;

import org.springframework.web.bind.annotation.GetMapping;

public interface PetApi {
    @GetMapping("/pets")
    String listPets();

    String notMapped(); // dead
}
